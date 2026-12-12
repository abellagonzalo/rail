package cli

import (
	"context"

	"github.com/abellagonzalo/rail/internal/engine"
)

// stageRunners sends each stage to the runner for its type: agent stages
// to the AgentRunner (§6), the rest to the shell runner (§3.2).
type stageRunners struct {
	shell, agent engine.StageRunner
}

func (s stageRunners) Run(ctx context.Context, req engine.Request) engine.StageResult {
	if req.Agent != nil {
		return s.agent.Run(ctx, req)
	}
	return s.shell.Run(ctx, req)
}
