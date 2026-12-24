package profile

import (
	"context"
	"sync"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/request"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/smithy-go/middleware"
	cblogger "github.com/cloud-barista/cb-log"
)

var cblog = cblogger.GetLogger("CLOUD-BARISTA")

var AWSAPICallCount int
var AWSMutex sync.Mutex

func incrementCallCount() {
	AWSMutex.Lock()
	defer AWSMutex.Unlock()
	AWSAPICallCount++
}

func ResetCallCount() {
	AWSMutex.Lock()
	defer AWSMutex.Unlock()
	AWSAPICallCount = 0
}

func GetCallCount() int {
	AWSMutex.Lock()
	defer AWSMutex.Unlock()
	return AWSAPICallCount
}

// creates a new AWS session that counts the number of API calls made
func NewCountingSession(config *aws.Config) *session.Session {
	sess, err := session.NewSession(config)
	if err != nil {
		cblog.Error("Could not create AWS session", err)
		return nil
	}

	// increment the call count for each API call with callback
	sess.Handlers.Send.PushFront(func(r *request.Request) {
		incrementCallCount()
	})

	return sess
}

// AddV2CallCounter counts aws-sdk-go-v2 API calls in the same counter.
// It runs after the retry middleware, so every attempt is counted, like the v1 Send handler.
func AddV2CallCounter(stack *middleware.Stack) error {
	return stack.Finalize.Add(middleware.FinalizeMiddlewareFunc("CBSpiderCallCount",
		func(ctx context.Context, in middleware.FinalizeInput, next middleware.FinalizeHandler) (middleware.FinalizeOutput, middleware.Metadata, error) {
			incrementCallCount()
			return next.HandleFinalize(ctx, in)
		}), middleware.After)
}
