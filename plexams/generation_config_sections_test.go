package plexams

import (
	"testing"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/examplan"
)

// A stored config from before the parallel-section weight reads 0 and gets the tuned
// default; a configured value reaches the solver weights.
func TestParallelSectionWeightBackfillAndUse(t *testing.T) {
	def := examplan.DefaultWeights().Section

	cfg := &model.GenerationConfig{ExamAdjacent: 2500} // exam weights present, sections missing
	fillExamWeightDefaults(cfg)
	if cfg.ExamParallelSections != def {
		t.Errorf("backfill: got %v, want %v", cfg.ExamParallelSections, def)
	}
	if w := examScheduleWeights(cfg); w.Section != def {
		t.Errorf("weights: got %v, want %v", w.Section, def)
	}

	cfg.ExamParallelSections = 123
	if w := examScheduleWeights(cfg); w.Section != 123 {
		t.Errorf("configured weight not used: got %v", w.Section)
	}
}
