package plexams

import "testing"

func TestUploadPlanCondition(t *testing.T) {
	cases := []struct {
		rooms, invigilators, draftSent bool
		want                           string
	}{
		{false, false, false, condDraftUploaded},
		{false, false, true, condExamPlanUploaded},
		{true, false, true, condRoomPlanUploaded},
		{true, false, false, condRoomPlanUploaded},
		{true, true, true, condInvigilationPlanUploaded},
		{false, true, false, condInvigilationPlanUploaded},
	}
	for _, c := range cases {
		if got := uploadPlanCondition(c.rooms, c.invigilators, c.draftSent); got != c.want {
			t.Errorf("uploadPlanCondition(%v, %v, %v) = %s, want %s", c.rooms, c.invigilators, c.draftSent, got, c.want)
		}
	}
}
