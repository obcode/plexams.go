package graph

import (
	"context"
	"testing"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams"
)

func TestStreamReporterCodedWarning(t *testing.T) {
	ch := make(chan *model.LogLine, 1)
	var r plexams.Reporter = newStreamReporter(context.Background(), ch)
	cw, ok := r.(plexams.CodedWarner)
	if !ok {
		t.Fatal("the stream reporter must support coded warnings")
	}
	cw.WarnCodef(plexams.WarnCodeZPARegRejections, "%d abgelehnt", 3)
	line := <-ch
	if line.Level != model.LogLevelWarn || line.Code == nil ||
		*line.Code != plexams.WarnCodeZPARegRejections || line.Text != "3 abgelehnt" {
		t.Errorf("unexpected line: %+v", line)
	}
}
