// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// Log Analytics: multi-cloud analytics (calls, latency, errors, resource creation, ...)
// extracted from the Call-Log (log/calllog/calllogs*.log) and the Spider Log (log/cblogs*.log).
//
// by CB-Spider Team, 2026.12.

package adminweb

import (
	"bufio"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/labstack/echo/v4"
	"gopkg.in/yaml.v3"
)

// ---------------------------------------------------------------------------
// Parsed records
// ---------------------------------------------------------------------------

// callRec is one Call-Log record ([HISCALL] line): one CSP API call made by a driver.
type callRec struct {
	T       time.Time
	CSP     string
	Region  string
	RType   string
	ResName string
	API     string
	Op      string // Create | Read | Update | Delete | Other
	Elapsed float64
	ErrNorm string // normalized error message (grouping key), "" if success
	ErrRaw  string // first line of the raw error message (sample)
	ErrCat  string // error category
}

// cbRec is one Spider Log (cblogs) record.
type cbRec struct {
	T       time.Time
	Level   string
	Source  string // file:line
	Func    string // short function name
	Layer   string // Runtime | REST | Driver | Other
	CSP     string // CSP of the driver, or inferred from a connection name in the message
	MsgNorm string // only for ERROR/WARNING
	MsgRaw  string // only for ERROR/WARNING
	Cat     string // error category, only for ERROR/WARNING
}

type fileCacheEntry struct {
	size  int64
	mod   time.Time
	calls []callRec
	cbs   []cbRec
}

var (
	logAnalyticsCacheMu sync.Mutex
	logAnalyticsCache   = map[string]*fileCacheEntry{}
)

// ---------------------------------------------------------------------------
// Log file locations
// ---------------------------------------------------------------------------

// logFileFromConf returns logfileinfo.filename of a cb-log/call-log config file, or the default.
func logFileFromConf(confFile, defaultPath string) string {
	root := os.Getenv("CBSPIDER_ROOT")
	data, err := os.ReadFile(filepath.Join(root, "conf", confFile))
	if err == nil {
		var conf struct {
			LogFileInfo struct {
				Filename string `yaml:"filename"`
			} `yaml:"logfileinfo"`
		}
		if yaml.Unmarshal(data, &conf) == nil && conf.LogFileInfo.Filename != "" {
			return os.ExpandEnv(conf.LogFileInfo.Filename)
		}
	}
	return filepath.Join(root, defaultPath)
}

// rotatedLogFiles returns the active log file and its rotated backups (<base>-<timestamp><ext>).
func rotatedLogFiles(activeFile string) []string {
	ext := filepath.Ext(activeFile)
	base := strings.TrimSuffix(activeFile, ext)
	files, _ := filepath.Glob(base + "*" + ext)
	sort.Strings(files)
	return files
}

// ---------------------------------------------------------------------------
// Parsing helpers
// ---------------------------------------------------------------------------

const logTimeLayout = "2006-01-02 15:04:05"

// callField returns the value of `"key" : "value"` in a call-log record.
func callField(s, key string) string {
	marker := `"` + key + `" : "`
	i := strings.Index(s, marker)
	if i < 0 {
		return ""
	}
	rest := s[i+len(marker):]
	if j := strings.Index(rest, `", "`); j >= 0 {
		return rest[:j]
	}
	return strings.TrimSuffix(strings.TrimRight(rest, " \r\n"), `"`)
}

var rtypeAlias = map[string]string{
	"NETWORKLOADBALANCE":  "NLB",
	"NETWORKLOADBALANCER": "NLB",
	"MYIMAGE":             "MYIMAGE",
	"VPC/SUBNET":          "VPC/SUBNET",
}

func normRType(s string) string {
	u := strings.ToUpper(strings.TrimSpace(s))
	if a, ok := rtypeAlias[u]; ok {
		return a
	}
	if u == "" {
		return "UNKNOWN"
	}
	return u
}

var opPrefixes = []struct {
	op       string
	prefixes []string
}{
	{"Delete", []string{"delete", "terminate", "remove", "release", "deregister", "destroy", "drop", "cleanup", "unregister", "deallocate"}},
	{"Create", []string{"create", "run", "add", "allocate", "import", "register", "insert", "new", "startvm", "copy", "clone", "provision", "build", "put"}},
	{"Update", []string{"update", "modify", "set", "attach", "detach", "associate", "disassociate", "change", "reboot", "stop", "start", "resume", "suspend", "resize", "authorize", "revoke", "enable", "disable", "replace", "patch", "assign", "unassign", "bind", "unbind", "upgrade", "scale", "reset", "tag", "untag"}},
	{"Read", []string{"get", "list", "describe", "find", "is", "check", "query", "wait", "search", "lookup", "count", "fetch", "show", "retrieve", "read", "inquiry", "head", "validate", "exist"}},
}

// classifyOp classifies a CSP API name (e.g. "CreateVpc()", "Firewalls.Delete()", "CB-Spider:TerminateVM()").
func classifyOp(api string) string {
	name := strings.TrimSuffix(strings.TrimSpace(api), "()")
	// REST style API names, e.g. "POST /v3.0/db-instances"
	if sp := strings.IndexByte(name, ' '); sp > 0 {
		switch strings.ToUpper(name[:sp]) {
		case "POST":
			return "Create"
		case "GET", "HEAD":
			return "Read"
		case "PUT", "PATCH":
			return "Update"
		case "DELETE":
			return "Delete"
		}
	}
	if i := strings.LastIndexAny(name, ".:"); i >= 0 {
		name = name[i+1:]
	}
	name = strings.ToLower(name)
	for _, g := range opPrefixes {
		for _, p := range g.prefixes {
			if strings.HasPrefix(name, p) {
				return g.op
			}
		}
	}
	return "Other"
}

var (
	reUUID    = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)
	reURL     = regexp.MustCompile(`https?://[^\s"']+`)
	reQuoted  = regexp.MustCompile(`'[^']*'|\[[^\]]{1,80}\]`)
	reResID   = regexp.MustCompile(`\b[A-Za-z]+[-_][A-Za-z0-9_-]*[0-9][A-Za-z0-9_-]*\b`)
	reHex     = regexp.MustCompile(`\b[0-9a-fA-F]{8,}\b`)
	reNum     = regexp.MustCompile(`\b\d{4,}\b`)
	reSpaces  = regexp.MustCompile(`\s+`)
	reReqID   = regexp.MustCompile(`(?i)(,?\s*request\s?id\s*[:=].*$)`)
	reConnCSP = regexp.MustCompile(`\b(aws|azure|gcp|alibaba|tencent|ibm|openstack|ncp|nhn|kt|ktclassic|mock)[-_]`)
)

// firstLine returns the first non-empty line of s, trimmed.
func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		l = strings.Trim(strings.TrimSpace(l), `"`)
		if l != "" && strings.Trim(l, "-{}[] ") != "" {
			return l
		}
	}
	return strings.TrimSpace(s)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

var reErrCode = regexp.MustCompile(`(?im)^\s*(?:"?code"?\s*:\s*"?|error\s?code\s*:\s*)([A-Za-z][\w.]+)`)

// summaryLine returns the first line of a message, plus its error code when the message is
// multi-line and has one (e.g. Alibaba "SDK.ServerError\nErrorCode: DependencyViolation.Rds",
// Azure "... GET <url>\n...\nERROR CODE: ResourceNotFound").
func summaryLine(s string) string {
	line := firstLine(s)
	if strings.Contains(s, "\n") {
		if m := reErrCode.FindStringSubmatch(s); m != nil && !strings.Contains(line, m[1]) {
			line += " [" + m[1] + "]"
		}
	}
	return line
}

// normalizeMsg turns an error message into a grouping key by masking IDs, URLs, names and numbers.
func normalizeMsg(s string) string {
	code := ""
	if line := summaryLine(s); line != firstLine(s) {
		code = line[len(firstLine(s)):]
	}
	s = firstLine(s)
	s = reReqID.ReplaceAllString(s, "")
	s = reURL.ReplaceAllString(s, "<url>")
	s = reUUID.ReplaceAllString(s, "<uuid>")
	s = reQuoted.ReplaceAllString(s, "<name>")
	s = reResID.ReplaceAllString(s, "<id>")
	s = reHex.ReplaceAllString(s, "<hex>")
	s = reNum.ReplaceAllString(s, "<n>")
	s = reSpaces.ReplaceAllString(s, " ")
	return truncate(strings.TrimSpace(s), 200) + code
}

var errCategories = []struct {
	cat      string
	keywords []string
}{
	{"Auth/Permission", []string{"unauthorized", "forbidden", "permission", "access denied", "accessdenied", "not authorized", "authenticat", "credential", "invalidaccesskey", "signature", " 401", " 403", "status code: 403", "status code: 401"}},
	{"Quota/Limit", []string{"quota", "limitexceeded", "limit exceeded", "exceeded", "insufficient", "too many", "throttl", "rate limit", "capacity"}},
	{"Not Found", []string{"not found", "notfound", "does not exist", "doesn't exist", "not exist", "no result", "404", "cannot find", "can't find", "failed to find", "no such", "nonexist"}},
	{"Dependency/In Use", []string{"dependency", "depends on", "in use", "inuse", "still", "conflict", "409", "being used", "has dependent", "contains a"}},
	{"Busy/Invalid State", []string{"busy", "incorrectinstancestatus", "status does not support", "invalidstate", "invalid state", "initializing", "pending", "retry later", "in progress", "not ready", "currently", "is being", "state of"}},
	{"Timeout/Network", []string{"timeout", "timed out", "deadline", "connection refused", "connection reset", "eof", "no such host", "tls", "dial tcp", "network is unreachable"}},
	{"Invalid Request", []string{"invalid", "bad request", "400", "malformed", "not support", "unsupported", "required", "must be", "wrong", "illegal", "validation", "parameter"}},
	{"Server Error", []string{"servererror", "internal", "500", "502", "503", "service unavailable", "server error"}},
	{"Already Exists", []string{"already exist", "duplicate", "alreadyexist"}},
}

func categorizeErr(msg string) string {
	m := strings.ToLower(msg)
	// "already exists" is checked first: it is a definite category and would otherwise match "exist"
	if strings.Contains(m, "already exist") || strings.Contains(m, "duplicate") || strings.Contains(m, "alreadyexist") {
		return "Already Exists"
	}
	for _, c := range errCategories {
		for _, k := range c.keywords {
			if strings.Contains(m, k) {
				return c.cat
			}
		}
	}
	return "Other"
}

// readRecords splits a log file into records: a record starts at a line with the prefix,
// and the following lines without it (multi-line messages) belong to the same record.
func readRecords(path, prefix string, fn func(rec string)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			fn(cur.String())
			cur.Reset()
		}
	}
	for {
		line, err := r.ReadString('\n')
		if len(line) > 0 {
			line = strings.TrimRight(line, "\r\n")
			if strings.HasPrefix(line, prefix) {
				flush()
				cur.WriteString(line)
			} else if cur.Len() > 0 && cur.Len() < 64*1024 {
				cur.WriteByte('\n')
				cur.WriteString(line)
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	flush()
	return nil
}

// parseCallLogFile parses one Call-Log file.
func parseCallLogFile(path string) []callRec {
	intern := map[string]string{}
	in := func(s string) string {
		if v, ok := intern[s]; ok {
			return v
		}
		intern[s] = s
		return s
	}
	var out []callRec
	_ = readRecords(path, "[HISCALL]", func(rec string) {
		// [HISCALL].[ip] 2026-07-19 12:30:22 (Sunday) <func>():<line> - "CloudOS" : ...
		i := strings.Index(rec, "] ")
		if i < 0 || len(rec) < i+2+19 {
			return
		}
		t, err := time.ParseInLocation(logTimeLayout, rec[i+2:i+2+19], time.Local)
		if err != nil {
			return
		}
		csp := strings.ToUpper(callField(rec, "CloudOS"))
		if csp == "" {
			return
		}
		api := callField(rec, "CloudOSAPI")
		elapsed, _ := strconv.ParseFloat(strings.TrimSpace(callField(rec, "ElapsedTime")), 64)
		c := callRec{
			T:       t,
			CSP:     in(csp),
			Region:  in(callField(rec, "RegionZone")),
			RType:   in(normRType(callField(rec, "ResourceType"))),
			API:     in(api),
			Op:      classifyOp(api),
			Elapsed: elapsed,
		}
		if msg := strings.TrimSpace(callField(rec, "ErrorMSG")); msg != "" {
			c.ErrNorm = in(normalizeMsg(msg))
			c.ErrRaw = truncate(summaryLine(msg), 300)
			c.ErrCat = categorizeErr(msg)
		}
		if c.Op == "Create" {
			c.ResName = callField(rec, "ResourceName")
		}
		out = append(out, c)
	})
	return out
}

// parseCBLogFile parses one Spider Log (cblogs) file.
func parseCBLogFile(path string) []cbRec {
	intern := map[string]string{}
	in := func(s string) string {
		if v, ok := intern[s]; ok {
			return v
		}
		intern[s] = s
		return s
	}
	var out []cbRec
	_ = readRecords(path, "[CB-SPIDER].[", func(rec string) {
		// [CB-SPIDER].[ERROR]: 2026-11-18 07:57:11 VMManager.go:647, github.com/.../common-runtime.StartVM() - msg
		const p = "[CB-SPIDER].["
		j := strings.Index(rec, "]: ")
		if j < 0 || len(rec) < j+3+19 {
			return
		}
		level := strings.ToUpper(rec[len(p):j])
		if level == "WARN" {
			level = "WARNING"
		}
		t, err := time.ParseInLocation(logTimeLayout, rec[j+3:j+3+19], time.Local)
		if err != nil {
			return
		}
		rest := strings.TrimSpace(rec[j+3+19:])
		c := cbRec{T: t, Level: in(level)}
		if k := strings.Index(rest, ", "); k >= 0 {
			c.Source = in(rest[:k])
			rest = rest[k+2:]
		}
		fn, msg := rest, ""
		if k := strings.Index(rest, " - "); k >= 0 {
			fn, msg = rest[:k], rest[k+3:]
		}
		switch {
		case strings.Contains(fn, "/drivers/"):
			c.Layer = "Driver"
			d := fn[strings.Index(fn, "/drivers/")+len("/drivers/"):]
			if k := strings.IndexAny(d, "/."); k >= 0 {
				d = d[:k]
			}
			c.CSP = in(strings.ToUpper(d))
		case strings.Contains(fn, "common-runtime"):
			c.Layer = "Runtime"
		case strings.Contains(fn, "rest-runtime"):
			c.Layer = "REST"
		default:
			c.Layer = "Other"
		}
		short := fn
		if k := strings.LastIndex(short, "/"); k >= 0 {
			short = short[k+1:]
		}
		c.Func = in(short)
		if level == "ERROR" || level == "WARNING" {
			if c.CSP == "" {
				if m := reConnCSP.FindStringSubmatch(strings.ToLower(msg)); m != nil {
					c.CSP = in(strings.ToUpper(m[1]))
				}
			}
			c.MsgNorm = in(normalizeMsg(msg))
			c.MsgRaw = truncate(summaryLine(msg), 300)
			c.Cat = categorizeErr(msg)
		}
		out = append(out, c)
	})
	return out
}

// cachedParse returns the parsed records of a file, re-parsing only when its size/mtime changed.
func cachedParse(path string, isCallLog bool) (*fileCacheEntry, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	logAnalyticsCacheMu.Lock()
	e, ok := logAnalyticsCache[path]
	logAnalyticsCacheMu.Unlock()
	if ok && e.size == st.Size() && e.mod.Equal(st.ModTime()) {
		return e, nil
	}
	e = &fileCacheEntry{size: st.Size(), mod: st.ModTime()}
	if isCallLog {
		e.calls = parseCallLogFile(path)
	} else {
		e.cbs = parseCBLogFile(path)
	}
	logAnalyticsCacheMu.Lock()
	logAnalyticsCache[path] = e
	logAnalyticsCacheMu.Unlock()
	return e, nil
}

// ---------------------------------------------------------------------------
// Aggregation
// ---------------------------------------------------------------------------

type laFileInfo struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Records int    `json:"records"`
}

type laLatency struct {
	Avg float64 `json:"avg"`
	P5  float64 `json:"p5"`
	P25 float64 `json:"p25"`
	P50 float64 `json:"p50"`
	P75 float64 `json:"p75"`
	P95 float64 `json:"p95"`
	P99 float64 `json:"p99"`
	Max float64 `json:"max"`
}

type laGroupStat struct {
	CSP       string    `json:"csp,omitempty"`
	RType     string    `json:"rtype,omitempty"`
	API       string    `json:"api,omitempty"`
	Region    string    `json:"region,omitempty"`
	Op        string    `json:"op,omitempty"`
	Calls     int       `json:"calls"`
	Errors    int       `json:"errors"`
	ErrorRate float64   `json:"errorRate"`
	Latency   laLatency `json:"latency"`
	Unique    int       `json:"unique,omitempty"` // unique resource names (create)
	Regions   int       `json:"regions,omitempty"`
	APIs      int       `json:"apis,omitempty"`
}

type laTopMsg struct {
	CSP      string `json:"csp,omitempty"`
	RType    string `json:"rtype,omitempty"`
	API      string `json:"api,omitempty"`
	Category string `json:"category,omitempty"`
	Level    string `json:"level,omitempty"`
	Source   string `json:"source,omitempty"`
	Message  string `json:"message"`
	Sample   string `json:"sample"`
	Count    int    `json:"count"`
	LastSeen string `json:"lastSeen"`
}

type laTimeline struct {
	Bucket string           `json:"bucket"` // hour | day | week
	Labels []string         `json:"labels"`
	Series map[string][]int `json:"series"`
	Errors []int            `json:"errors"`
}

type laResponse struct {
	Meta struct {
		CallLogFiles []laFileInfo `json:"callLogFiles"`
		CBLogFiles   []laFileInfo `json:"cbLogFiles"`
		DataMin      string       `json:"dataMin"`
		DataMax      string       `json:"dataMax"`
		From         string       `json:"from"`
		To           string       `json:"to"`
		AllCSPs      []string     `json:"allCSPs"` // ordered by total calls in all data: fixed color order
		AllRTypes    []string     `json:"allRTypes"`
		ParseMs      int64        `json:"parseMs"`
	} `json:"meta"`
	KPI struct {
		Calls       int       `json:"calls"`
		Errors      int       `json:"errors"`
		ErrorRate   float64   `json:"errorRate"`
		CSPs        int       `json:"csps"`
		Regions     int       `json:"regions"`
		RTypes      int       `json:"rtypes"`
		APIs        int       `json:"apis"`
		Latency     laLatency `json:"latency"`
		Creates     int       `json:"creates"`
		CreateErrs  int       `json:"createErrors"`
		Deletes     int       `json:"deletes"`
		DeleteErrs  int       `json:"deleteErrors"`
		CreatedRsrc int       `json:"createdResources"`
	} `json:"kpi"`
	Timeline   laTimeline                `json:"timeline"`
	CSPStats   []laGroupStat             `json:"cspStats"`
	Matrix     []laGroupStat             `json:"matrix"` // CSP x RType
	OpMix      map[string]map[string]int `json:"opMix"`  // CSP -> Op -> calls
	OpErr      map[string]map[string]int `json:"opErr"`  // CSP -> Op -> errors
	CreateStat []laGroupStat             `json:"createStats"`
	DeleteStat []laGroupStat             `json:"deleteStats"`
	ErrCats    map[string]map[string]int `json:"errCats"` // CSP -> category -> count
	TopErrors  []laTopMsg                `json:"topErrors"`
	SlowAPIs   []laGroupStat             `json:"slowAPIs"`
	Regions    []laGroupStat             `json:"regions"`
	CBLog      struct {
		Levels      map[string]int `json:"levels"`
		Timeline    laTimeline     `json:"timeline"` // Series: ERROR, WARNING
		ByLayer     map[string]int `json:"byLayer"`  // errors by layer
		ByCSP       map[string]int `json:"byCSP"`    // errors by CSP (driver or connection name)
		TopSources  []laTopMsg     `json:"topSources"`
		TopMessages []laTopMsg     `json:"topMessages"`
	} `json:"cblog"`
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := p * float64(len(sorted)-1)
	lo := int(math.Floor(idx))
	hi := int(math.Ceil(idx))
	if lo == hi {
		return sorted[lo]
	}
	return sorted[lo] + (sorted[hi]-sorted[lo])*(idx-float64(lo))
}

func round4(v float64) float64 { return math.Round(v*10000) / 10000 }

func latencyOf(v []float64) laLatency {
	if len(v) == 0 {
		return laLatency{}
	}
	sort.Float64s(v)
	sum := 0.0
	for _, x := range v {
		sum += x
	}
	return laLatency{
		Avg: round4(sum / float64(len(v))),
		P5:  round4(percentile(v, 0.05)),
		P25: round4(percentile(v, 0.25)),
		P50: round4(percentile(v, 0.50)),
		P75: round4(percentile(v, 0.75)),
		P95: round4(percentile(v, 0.95)),
		P99: round4(percentile(v, 0.99)),
		Max: round4(v[len(v)-1]),
	}
}

type groupAcc struct {
	key     laGroupStat
	lat     []float64
	errors  int
	unique  map[string]struct{}
	regions map[string]struct{}
	apis    map[string]struct{}
}

func (g *groupAcc) add(c *callRec) {
	g.lat = append(g.lat, c.Elapsed)
	if c.ErrNorm != "" {
		g.errors++
	}
}

func (g *groupAcc) stat() laGroupStat {
	s := g.key
	s.Calls = len(g.lat)
	s.Errors = g.errors
	if s.Calls > 0 {
		s.ErrorRate = round4(float64(g.errors) / float64(s.Calls))
	}
	s.Latency = latencyOf(g.lat)
	s.Unique = len(g.unique)
	s.Regions = len(g.regions)
	s.APIs = len(g.apis)
	return s
}

type groupMap map[string]*groupAcc

func (m groupMap) get(key string, proto laGroupStat) *groupAcc {
	g, ok := m[key]
	if !ok {
		g = &groupAcc{key: proto}
		m[key] = g
	}
	return g
}

func (m groupMap) stats() []laGroupStat {
	out := make([]laGroupStat, 0, len(m))
	for _, g := range m {
		out = append(out, g.stat())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Calls > out[j].Calls })
	return out
}

// bucketizer picks hour/day/week buckets for a time span.
type bucketizer struct {
	unit  string
	start time.Time
	step  time.Duration
	n     int
}

func newBucketizer(from, to time.Time) bucketizer {
	span := to.Sub(from)
	b := bucketizer{}
	switch {
	case span <= 72*time.Hour:
		b.unit, b.step = "hour", time.Hour
		b.start = from.Truncate(time.Hour)
	case span <= 180*24*time.Hour:
		b.unit, b.step = "day", 24*time.Hour
		b.start = time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.Local)
	default:
		b.unit, b.step = "week", 7*24*time.Hour
		d := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.Local)
		b.start = d.AddDate(0, 0, -int(d.Weekday()))
	}
	b.n = int(to.Sub(b.start)/b.step) + 1
	if b.n < 1 {
		b.n = 1
	}
	return b
}

func (b bucketizer) index(t time.Time) int {
	i := int(t.Sub(b.start) / b.step)
	if i < 0 {
		i = 0
	}
	if i >= b.n {
		i = b.n - 1
	}
	return i
}

func (b bucketizer) labels() []string {
	out := make([]string, b.n)
	for i := 0; i < b.n; i++ {
		t := b.start.Add(time.Duration(i) * b.step)
		if b.unit == "hour" {
			out[i] = t.Format("2006-01-02 15:00")
		} else {
			out[i] = t.Format("2006-01-02")
		}
	}
	return out
}

func splitParam(s string) map[string]bool {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	m := map[string]bool{}
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			m[strings.ToUpper(v)] = true
		}
	}
	return m
}

func parseTimeParam(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04", "2006-01-02T15:04:05", logTimeLayout, "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// topMsgs keeps the N most frequent messages.
type msgAcc struct {
	m    laTopMsg
	last time.Time
}

func topN(m map[string]*msgAcc, n int) []laTopMsg {
	list := make([]*msgAcc, 0, len(m))
	for _, v := range m {
		list = append(list, v)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].m.Count != list[j].m.Count {
			return list[i].m.Count > list[j].m.Count
		}
		return list[i].last.After(list[j].last)
	})
	if len(list) > n {
		list = list[:n]
	}
	out := make([]laTopMsg, len(list))
	for i, v := range list {
		out[i] = v.m
		out[i].LastSeen = v.last.Format(logTimeLayout)
	}
	return out
}

// LogAnalytics serves the Log Analytics page.
func LogAnalytics(c echo.Context) error {
	templatePath := filepath.Join(os.Getenv("CBSPIDER_ROOT"), "/api-runtime/rest-runtime/admin-web/html/log-analytics.html")
	return c.File(templatePath)
}

// LogAnalyticsData returns the aggregated analytics as JSON.
//
//	query: range=24h|7d|30d|all (relative to the latest log record), from, to (override range),
//	       csp=AWS,GCP  rtype=VM,DISK
func LogAnalyticsData(c echo.Context) error {
	started := time.Now()
	resp := laResponse{}

	// ---- load (cached) records
	var calls []callRec
	for _, f := range rotatedLogFiles(logFileFromConf("calllog_conf.yaml", "log/calllog/calllogs.log")) {
		e, err := cachedParse(f, true)
		if err != nil {
			continue
		}
		resp.Meta.CallLogFiles = append(resp.Meta.CallLogFiles, laFileInfo{Name: filepath.Base(f), Size: e.size, Records: len(e.calls)})
		calls = append(calls, e.calls...)
	}
	var cbs []cbRec
	for _, f := range rotatedLogFiles(logFileFromConf("log_conf.yaml", "log/cblogs.log")) {
		e, err := cachedParse(f, false)
		if err != nil {
			continue
		}
		resp.Meta.CBLogFiles = append(resp.Meta.CBLogFiles, laFileInfo{Name: filepath.Base(f), Size: e.size, Records: len(e.cbs)})
		cbs = append(cbs, e.cbs...)
	}

	// ---- data range & stable dimension lists (from all data, so colors don't change with filters)
	var dataMin, dataMax time.Time
	cspTotal := map[string]int{}
	rtypeTotal := map[string]int{}
	for i := range calls {
		t := calls[i].T
		if dataMin.IsZero() || t.Before(dataMin) {
			dataMin = t
		}
		if t.After(dataMax) {
			dataMax = t
		}
		cspTotal[calls[i].CSP]++
		rtypeTotal[calls[i].RType]++
	}
	for i := range cbs {
		t := cbs[i].T
		if dataMin.IsZero() || t.Before(dataMin) {
			dataMin = t
		}
		if t.After(dataMax) {
			dataMax = t
		}
	}
	keysByCount := func(m map[string]int) []string {
		out := make([]string, 0, len(m))
		for k := range m {
			out = append(out, k)
		}
		sort.Slice(out, func(i, j int) bool {
			if m[out[i]] != m[out[j]] {
				return m[out[i]] > m[out[j]]
			}
			return out[i] < out[j]
		})
		return out
	}
	resp.Meta.AllCSPs = keysByCount(cspTotal)
	resp.Meta.AllRTypes = keysByCount(rtypeTotal)
	if !dataMin.IsZero() {
		resp.Meta.DataMin = dataMin.Format(logTimeLayout)
		resp.Meta.DataMax = dataMax.Format(logTimeLayout)
	}

	// ---- filters
	from, to := dataMin, dataMax
	switch c.QueryParam("range") {
	case "1h":
		from = dataMax.Add(-time.Hour)
	case "24h":
		from = dataMax.Add(-24 * time.Hour)
	case "7d":
		from = dataMax.Add(-7 * 24 * time.Hour)
	case "30d":
		from = dataMax.Add(-30 * 24 * time.Hour)
	}
	if t, ok := parseTimeParam(c.QueryParam("from")); ok {
		from = t
	}
	if t, ok := parseTimeParam(c.QueryParam("to")); ok {
		to = t
	}
	if from.Before(dataMin) {
		from = dataMin
	}
	if to.Before(from) {
		to = from
	}
	resp.Meta.From = from.Format(logTimeLayout)
	resp.Meta.To = to.Format(logTimeLayout)
	cspF := splitParam(c.QueryParam("csp"))
	rtypeF := splitParam(c.QueryParam("rtype"))
	inRange := func(t time.Time) bool { return !t.Before(from) && !t.After(to) }

	// ---- call-log aggregation
	bz := newBucketizer(from, to)
	resp.Timeline = laTimeline{Bucket: bz.unit, Labels: bz.labels(), Series: map[string][]int{}, Errors: make([]int, bz.n)}

	byCSP, byMatrix, byCreate, byDelete, byAPI, byRegion := groupMap{}, groupMap{}, groupMap{}, groupMap{}, groupMap{}, groupMap{}
	resp.OpMix = map[string]map[string]int{}
	resp.OpErr = map[string]map[string]int{}
	resp.ErrCats = map[string]map[string]int{}
	topErr := map[string]*msgAcc{}
	var allLat []float64
	regions, rtypes, apis := map[string]bool{}, map[string]bool{}, map[string]bool{}
	created := map[string]bool{}

	for i := range calls {
		cr := &calls[i]
		if !inRange(cr.T) || (cspF != nil && !cspF[cr.CSP]) || (rtypeF != nil && !rtypeF[cr.RType]) {
			continue
		}
		isErr := cr.ErrNorm != ""
		resp.KPI.Calls++
		allLat = append(allLat, cr.Elapsed)
		regions[cr.CSP+"|"+cr.Region] = true
		rtypes[cr.RType] = true
		apis[cr.CSP+"|"+cr.API] = true

		ts := resp.Timeline.Series[cr.CSP]
		if ts == nil {
			ts = make([]int, bz.n)
			resp.Timeline.Series[cr.CSP] = ts
		}
		bi := bz.index(cr.T)
		ts[bi]++

		g := byCSP.get(cr.CSP, laGroupStat{CSP: cr.CSP})
		g.add(cr)
		if g.regions == nil {
			g.regions, g.apis = map[string]struct{}{}, map[string]struct{}{}
		}
		g.regions[cr.Region] = struct{}{}
		g.apis[cr.API] = struct{}{}

		byMatrix.get(cr.CSP+"|"+cr.RType, laGroupStat{CSP: cr.CSP, RType: cr.RType}).add(cr)
		byAPI.get(cr.CSP+"|"+cr.API, laGroupStat{CSP: cr.CSP, API: cr.API, RType: cr.RType, Op: cr.Op}).add(cr)
		byRegion.get(cr.CSP+"|"+cr.Region, laGroupStat{CSP: cr.CSP, Region: cr.Region}).add(cr)

		if resp.OpMix[cr.CSP] == nil {
			resp.OpMix[cr.CSP] = map[string]int{}
			resp.OpErr[cr.CSP] = map[string]int{}
		}
		resp.OpMix[cr.CSP][cr.Op]++

		switch cr.Op {
		case "Create":
			resp.KPI.Creates++
			cg := byCreate.get(cr.CSP+"|"+cr.RType, laGroupStat{CSP: cr.CSP, RType: cr.RType})
			cg.add(cr)
			if isErr {
				resp.KPI.CreateErrs++
			} else if cr.ResName != "" {
				if cg.unique == nil {
					cg.unique = map[string]struct{}{}
				}
				cg.unique[cr.ResName] = struct{}{}
				created[cr.CSP+"|"+cr.RType+"|"+cr.ResName] = true
			}
		case "Delete":
			resp.KPI.Deletes++
			byDelete.get(cr.CSP+"|"+cr.RType, laGroupStat{CSP: cr.CSP, RType: cr.RType}).add(cr)
			if isErr {
				resp.KPI.DeleteErrs++
			}
		}

		if isErr {
			resp.KPI.Errors++
			resp.Timeline.Errors[bi]++
			resp.OpErr[cr.CSP][cr.Op]++
			if resp.ErrCats[cr.CSP] == nil {
				resp.ErrCats[cr.CSP] = map[string]int{}
			}
			resp.ErrCats[cr.CSP][cr.ErrCat]++
			k := cr.CSP + "|" + cr.API + "|" + cr.ErrNorm
			m, ok := topErr[k]
			if !ok {
				m = &msgAcc{m: laTopMsg{CSP: cr.CSP, RType: cr.RType, API: cr.API, Category: cr.ErrCat, Message: cr.ErrNorm, Sample: cr.ErrRaw}}
				topErr[k] = m
			}
			m.m.Count++
			if cr.T.After(m.last) {
				m.last = cr.T
				m.m.Sample = cr.ErrRaw
			}
		}
	}

	if resp.KPI.Calls > 0 {
		resp.KPI.ErrorRate = round4(float64(resp.KPI.Errors) / float64(resp.KPI.Calls))
	}
	resp.KPI.CSPs = len(byCSP)
	resp.KPI.Regions = len(regions)
	resp.KPI.RTypes = len(rtypes)
	resp.KPI.APIs = len(apis)
	resp.KPI.Latency = latencyOf(allLat)
	resp.KPI.CreatedRsrc = len(created)

	resp.CSPStats = byCSP.stats()
	resp.Matrix = byMatrix.stats()
	resp.CreateStat = byCreate.stats()
	resp.DeleteStat = byDelete.stats()
	resp.TopErrors = topN(topErr, 50)

	// slow APIs: by p95, with at least 3 calls
	slow := []laGroupStat{}
	for _, s := range byAPI.stats() {
		if s.Calls >= 3 {
			slow = append(slow, s)
		}
	}
	sort.Slice(slow, func(i, j int) bool { return slow[i].Latency.P95 > slow[j].Latency.P95 })
	if len(slow) > 30 {
		slow = slow[:30]
	}
	resp.SlowAPIs = slow

	reg := byRegion.stats()
	if len(reg) > 40 {
		reg = reg[:40]
	}
	resp.Regions = reg

	// ---- Spider Log (cblogs) aggregation: time range filter + CSP filter (when the CSP is known)
	resp.CBLog.Levels = map[string]int{}
	resp.CBLog.ByLayer = map[string]int{}
	resp.CBLog.ByCSP = map[string]int{}
	resp.CBLog.Timeline = laTimeline{Bucket: bz.unit, Labels: resp.Timeline.Labels, Series: map[string][]int{"ERROR": make([]int, bz.n), "WARNING": make([]int, bz.n)}}
	topSrc := map[string]*msgAcc{}
	topMsg := map[string]*msgAcc{}
	for i := range cbs {
		r := &cbs[i]
		if !inRange(r.T) {
			continue
		}
		if cspF != nil && r.CSP != "" && !cspF[r.CSP] {
			continue
		}
		resp.CBLog.Levels[r.Level]++
		if r.Level != "ERROR" && r.Level != "WARNING" {
			continue
		}
		resp.CBLog.Timeline.Series[r.Level][bz.index(r.T)]++
		if r.Level != "ERROR" {
			continue
		}
		resp.CBLog.ByLayer[r.Layer]++
		if r.CSP != "" {
			resp.CBLog.ByCSP[r.CSP]++
		}
		sk := r.Source + "|" + r.Func
		s, ok := topSrc[sk]
		if !ok {
			s = &msgAcc{m: laTopMsg{Level: r.Level, Source: r.Source, Message: r.Func, CSP: r.CSP}}
			topSrc[sk] = s
		}
		s.m.Count++
		if r.T.After(s.last) {
			s.last = r.T
			s.m.Sample = r.MsgRaw
		}
		mk := r.MsgNorm
		m, ok := topMsg[mk]
		if !ok {
			m = &msgAcc{m: laTopMsg{Level: r.Level, Source: r.Source + " " + r.Func, Message: r.MsgNorm, CSP: r.CSP, Category: r.Cat}}
			topMsg[mk] = m
		}
		m.m.Count++
		if r.T.After(m.last) {
			m.last = r.T
			m.m.Sample = r.MsgRaw
		}
	}
	resp.CBLog.TopSources = topN(topSrc, 20)
	resp.CBLog.TopMessages = topN(topMsg, 30)

	resp.Meta.ParseMs = time.Since(started).Milliseconds()
	return c.JSON(http.StatusOK, resp)
}
