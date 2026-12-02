package spiderlib

import (
	"context"
	"io"
	"log/slog"
	"sync"

	cblogger "github.com/cloud-barista/cb-log"
	calllog "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	"github.com/sirupsen/logrus"
)

// The drivers log through two process-wide logrus loggers: cb-log (driver logs) and
// call-log (CSP API call history). Their defaults read CB-Spider config files and write
// ./log/cblogs.log; call-log even stops the process when $CBSPIDER_ROOT is not set.
// SpiderLib initializes both at package init, before any driver call, so that nothing is
// written to files and nothing depends on CB-Spider config files.

var (
	driverLogger *logrus.Logger
	callLogger   *logrus.Logger
	logMu        sync.Mutex
)

func init() {
	callLogger = calllog.InitWithoutConfig("HISCALL", io.Discard, "info")
	driverLogger = cblogger.GetLogger("CB-SPIDER") // process-wide singleton shared by all drivers
	resetLogger(driverLogger)
	resetLogger(callLogger)
}

// resetLogger removes file hooks and discards output.
func resetLogger(l *logrus.Logger) {
	l.ReplaceHooks(make(logrus.LevelHooks))
	l.SetOutput(io.Discard)
}

// SetLogger routes driver logs and CSP call-history logs to l. Pass nil to discard them
// again (the default). Logging is process-wide because the drivers share their loggers.
func SetLogger(l *slog.Logger) {
	logMu.Lock()
	defer logMu.Unlock()
	for _, lg := range []*logrus.Logger{driverLogger, callLogger} {
		resetLogger(lg)
		if l != nil {
			lg.AddHook(&slogHook{logger: l})
			lg.SetLevel(logrus.DebugLevel) // filtering is left to the slog handler
		}
	}
}

// slogHook forwards logrus entries to a slog.Logger.
type slogHook struct{ logger *slog.Logger }

func (h *slogHook) Levels() []logrus.Level { return logrus.AllLevels }

func (h *slogHook) Fire(e *logrus.Entry) error {
	attrs := make([]slog.Attr, 0, len(e.Data))
	for k, v := range e.Data {
		attrs = append(attrs, slog.Any(k, v))
	}
	if e.HasCaller() {
		attrs = append(attrs, slog.String("caller", e.Caller.Function))
	}
	h.logger.LogAttrs(context.Background(), toSlogLevel(e.Level), e.Message, attrs...)
	return nil
}

func toSlogLevel(l logrus.Level) slog.Level {
	switch l {
	case logrus.PanicLevel, logrus.FatalLevel, logrus.ErrorLevel:
		return slog.LevelError
	case logrus.WarnLevel:
		return slog.LevelWarn
	case logrus.InfoLevel:
		return slog.LevelInfo
	default:
		return slog.LevelDebug
	}
}
