package plexams

import (
	"encoding/json"
	"testing"

	"github.com/obcode/plexams.go/graph/model"
)

// fakeZPA mimics the ZPA's all-or-nothing chunk validation: registrations whose
// Program is "BAD" are rejected, and a chunk with any rejection stores nothing.
type fakeZPA struct {
	stored   map[string]bool
	requests int
	// refuseValid makes a chunk of only valid regs fail once more (size > 1).
	refuseValid bool
}

func (f *fakeZPA) post(regs []*model.ZPAStudentReg) (string, []byte, error) {
	f.requests++
	items := make([]map[string]string, len(regs))
	bad := false
	for i, r := range regs {
		items[i] = map[string]string{}
		if r.Program == "BAD" {
			items[i]["program"] = "Does not meet student's program"
			bad = true
		}
	}
	if !bad && f.refuseValid && len(regs) > 1 {
		items[0]["exam"] = "transient"
		bad = true
	}
	body, _ := json.Marshal(items)
	if bad {
		return "400 Bad Request", body, nil
	}
	for _, r := range regs {
		f.stored[r.Mtknr] = true
	}
	return "201 Created", body, nil
}

func regs(programs ...string) []*model.ZPAStudentReg {
	out := make([]*model.ZPAStudentReg, len(programs))
	for i, p := range programs {
		out[i] = &model.ZPAStudentReg{Mtknr: string(rune('a' + i)), Program: p}
	}
	return out
}

func TestUploadChunkAllValid(t *testing.T) {
	f := &fakeZPA{stored: map[string]bool{}}
	res, err := uploadStudentRegChunk(f.post, regs("IF", "IB", "DC"))
	if err != nil {
		t.Fatal(err)
	}
	if res.stored != 3 || len(res.rejected) != 0 || f.requests != 1 {
		t.Errorf("stored %d, rejected %d, requests %d", res.stored, len(res.rejected), f.requests)
	}
}

func TestUploadChunkResendsWithoutRejected(t *testing.T) {
	f := &fakeZPA{stored: map[string]bool{}}
	res, err := uploadStudentRegChunk(f.post, regs("IF", "BAD", "IB", "BAD"))
	if err != nil {
		t.Fatal(err)
	}
	if res.stored != 2 || len(f.stored) != 2 || !f.stored["a"] || !f.stored["c"] {
		t.Errorf("want a and c stored, got %v (stored %d)", f.stored, res.stored)
	}
	if len(res.rejected) != 2 || res.rejected[0].Registration.Mtknr != "b" || res.rejected[1].Registration.Mtknr != "d" {
		t.Errorf("want b and d rejected, got %+v", res.rejected)
	}
	if f.requests != 2 {
		t.Errorf("want 2 requests, got %d", f.requests)
	}
}

func TestUploadChunkFallsBackToSingles(t *testing.T) {
	f := &fakeZPA{stored: map[string]bool{}, refuseValid: true}
	res, err := uploadStudentRegChunk(f.post, regs("IF", "BAD", "IB", "DC"))
	if err != nil {
		t.Fatal(err)
	}
	// The second attempt flags "a" (transient); singles store c and d.
	if res.stored != 2 || !f.stored["c"] || !f.stored["d"] {
		t.Errorf("want c and d stored, got %v (stored %d)", f.stored, res.stored)
	}
	if len(res.rejected) != 2 {
		t.Errorf("want b and a rejected, got %d", len(res.rejected))
	}
}

func TestUploadChunk400WithoutDetailIsAnError(t *testing.T) {
	post := func([]*model.ZPAStudentReg) (string, []byte, error) {
		return "400 Bad Request", []byte(`[{},{}]`), nil
	}
	if _, err := uploadStudentRegChunk(post, regs("IF", "IB")); err == nil {
		t.Fatal("a 400 naming no rejected registration must be an error")
	}
}
