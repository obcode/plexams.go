package zpa

import (
	"encoding/json"
	"net/http"

	"github.com/obcode/plexams.go/graph/model"
)

// PostStudentRegsToZPA uploads one chunk of registrations. The ZPA answers with
// one error object per registration ({} when it was accepted). If at least one
// registration is rejected, the whole answer comes with 400 Bad Request — but the
// accepted ones are stored nevertheless. Such an answer is the normal per-item
// result, not a failed upload, so it is returned without an error and the caller
// collects the rejected registrations.
func (zpa *ZPA) PostStudentRegsToZPA(studentRegs []*model.ZPAStudentReg) (string, []byte, error) {
	const path = "application"
	resp, body, err := zpa.postRaw(path, studentRegs)
	if err != nil {
		return "", nil, err
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp.Status, body, nil
	}
	if resp.StatusCode == http.StatusBadRequest && isPerItemAnswer(body, len(studentRegs)) {
		return resp.Status, body, nil
	}
	return resp.Status, body, refused("Übertragung nach "+path, resp, body)
}

// isPerItemAnswer reports whether body is a JSON array with exactly one entry per
// posted registration.
func isPerItemAnswer(body []byte, n int) bool {
	var items []*model.ZPAStudentRegError
	if err := json.Unmarshal(body, &items); err != nil {
		return false
	}
	return len(items) == n
}
