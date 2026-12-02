package plexams

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/apierr"
)

// postRegsFunc posts registrations to the ZPA and returns its status and body.
type postRegsFunc func([]*model.ZPAStudentReg) (status string, body []byte, err error)

// chunkResult is the outcome of uploading one chunk of registrations.
type chunkResult struct {
	stored   int
	rejected []*model.RegWithError
	log      []string // one line per request, for the reporter
}

// uploadStudentRegChunk uploads one chunk of registrations.
//
// The ZPA validates a chunk as a whole: as soon as one registration is invalid it
// answers 400 with one error object per registration ({} for the valid ones) and
// stores nothing of the chunk. So after such an answer the chunk is sent once more
// without the rejected registrations. Should that be refused again, the remaining
// registrations are sent one by one, so a valid registration is never lost.
func uploadStudentRegChunk(post postRegsFunc, regs []*model.ZPAStudentReg) (*chunkResult, error) {
	res := &chunkResult{}

	accepted, rejected, status, err := postAndSplit(post, regs)
	if err != nil {
		return nil, err
	}
	res.rejected = append(res.rejected, rejected...)
	if isSuccess(status) {
		res.stored = len(regs)
		res.log = append(res.log, fmt.Sprintf("%d gesendet, ZPA: %s", len(regs), status))
		return res, nil
	}
	res.log = append(res.log, fmt.Sprintf("%d gesendet, %d abgelehnt, ZPA: %s — nichts gespeichert", len(regs), len(rejected), status))
	if len(accepted) == 0 {
		return res, nil
	}

	accepted2, rejected2, status, err := postAndSplit(post, accepted)
	if err != nil {
		return nil, err
	}
	if isSuccess(status) {
		res.stored = len(accepted)
		res.log = append(res.log, fmt.Sprintf("zweiter Versuch ohne die abgelehnten: %d gesendet, ZPA: %s", len(accepted), status))
		return res, nil
	}
	res.log = append(res.log, fmt.Sprintf("zweiter Versuch: %d gesendet, %d abgelehnt, ZPA: %s — sende einzeln", len(accepted), len(rejected2), status))
	res.rejected = append(res.rejected, rejected2...)

	for _, reg := range accepted2 {
		_, rej, status, err := postAndSplit(post, []*model.ZPAStudentReg{reg})
		if err != nil {
			return nil, err
		}
		if isSuccess(status) {
			res.stored++
			continue
		}
		res.rejected = append(res.rejected, rej...)
	}
	res.log = append(res.log, fmt.Sprintf("einzeln: %d von %d gespeichert", res.stored, len(accepted2)))
	return res, nil
}

// postAndSplit posts regs and splits them by the ZPA's per-item answer. A 2xx
// answer without a per-item list counts as everything accepted.
func postAndSplit(post postRegsFunc, regs []*model.ZPAStudentReg) (accepted []*model.ZPAStudentReg, rejected []*model.RegWithError, status string, err error) {
	status, body, err := post(regs)
	if err != nil {
		return nil, nil, status, err
	}

	var itemErrors []*model.ZPAStudentRegError
	if jsonErr := json.Unmarshal(body, &itemErrors); jsonErr != nil || len(itemErrors) != len(regs) {
		if isSuccess(status) {
			return regs, nil, status, nil
		}
		return nil, nil, status, apierr.Newf(apierr.CodeExternalZPA,
			"Das ZPA hat die Anmeldungen abgelehnt (%s), aber nicht gesagt, welche. Es wurde abgebrochen; bitte später noch einmal übertragen.", status)
	}

	for i, e := range itemErrors {
		if e == nil || noZPAStudRegError(e) {
			accepted = append(accepted, regs[i])
			continue
		}
		rejected = append(rejected, &model.RegWithError{Registration: regs[i], Error: e})
	}
	if !isSuccess(status) && len(rejected) == 0 {
		return nil, nil, status, apierr.Newf(apierr.CodeExternalZPA,
			"Das ZPA hat die Anmeldungen abgelehnt (%s), ohne einen Fehler zu nennen. Es wurde abgebrochen; bitte später noch einmal übertragen.", status)
	}
	return accepted, rejected, status, nil
}

func isSuccess(status string) bool {
	return strings.HasPrefix(status, "2")
}
