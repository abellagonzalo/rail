package pipeline_test

import (
	"testing"

	"github.com/abellagonzalo/rail/internal/pipeline"
)

func TestPlacementGroups(t *testing.T) {
	for _, tc := range []struct {
		p                pipeline.Placement
		inLoop, pipeHook bool
	}{
		{pipeline.PlaceTop, false, false},
		{pipeline.PlaceLoopBody, true, false},
		{pipeline.PlaceLoopOnError, true, false},
		{pipeline.PlaceLoopOnNeedsHuman, true, false},
		{pipeline.PlaceLoopFinally, true, false},
		{pipeline.PlacePipelineOnError, false, true},
		{pipeline.PlacePipelineOnNeedsHuman, false, true},
		{pipeline.PlacePipelineFinally, false, true},
	} {
		if got := tc.p.InLoop(); got != tc.inLoop {
			t.Errorf("%d.InLoop() = %v, want %v", tc.p, got, tc.inLoop)
		}
		if got := tc.p.InPipelineHook(); got != tc.pipeHook {
			t.Errorf("%d.InPipelineHook() = %v, want %v", tc.p, got, tc.pipeHook)
		}
	}
}
