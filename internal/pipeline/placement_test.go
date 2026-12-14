package pipeline_test

import (
	"testing"

	"github.com/abellagonzalo/rail/internal/pipeline"
)

func TestPlacementGroups(t *testing.T) {
	for _, tc := range []struct {
		p                          pipeline.Placement
		inLoop, loopHook, pipeHook bool
	}{
		{pipeline.PlaceTop, false, false, false},
		{pipeline.PlaceLoopBody, true, false, false},
		{pipeline.PlaceLoopOnError, true, true, false},
		{pipeline.PlaceLoopOnNeedsHuman, true, true, false},
		{pipeline.PlaceLoopFinally, true, true, false},
		{pipeline.PlacePipelineOnError, false, false, true},
		{pipeline.PlacePipelineOnNeedsHuman, false, false, true},
		{pipeline.PlacePipelineFinally, false, false, true},
	} {
		if got := tc.p.InLoop(); got != tc.inLoop {
			t.Errorf("%d.InLoop() = %v, want %v", tc.p, got, tc.inLoop)
		}
		if got := tc.p.InLoopHook(); got != tc.loopHook {
			t.Errorf("%d.InLoopHook() = %v, want %v", tc.p, got, tc.loopHook)
		}
		if got := tc.p.InPipelineHook(); got != tc.pipeHook {
			t.Errorf("%d.InPipelineHook() = %v, want %v", tc.p, got, tc.pipeHook)
		}
	}
}
