package agents

import (
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
)

func TestTemporalWaitsForVerifiedResult(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	a := &Activities{}
	env.RegisterActivityWithOptions(a.Launch, activity.RegisterOptions{Name: "AgentLaunch"})
	env.RegisterActivityWithOptions(a.Observe, activity.RegisterOptions{Name: "AgentObserve"})
	env.RegisterActivityWithOptions(a.Finish, activity.RegisterOptions{Name: "AgentFinish"})
	env.OnActivity("AgentLaunch", mock.Anything, "job").Return("t42", nil).Once()
	env.OnActivity("AgentObserve", mock.Anything, "job").Return(RuntimeState{Unknown: true, Detail: "temporary observation failure"}, nil).Once()
	env.OnActivity("AgentObserve", mock.Anything, "job").Return(RuntimeState{Done: true, Success: true}, nil).Once()
	env.OnActivity("AgentFinish", mock.Anything, "job", RuntimeState{Done: true, Success: true}).Return(nil).Once()
	env.SetTestTimeout(5 * time.Second)
	env.ExecuteWorkflow(AgentTaskWorkflow, "job")
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	env.AssertExpectations(t)
}
