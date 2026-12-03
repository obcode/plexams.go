package email

import "testing"

func TestChunkMails(t *testing.T) {
	mk := func(sizes ...int) []collectedMail {
		ms := make([]collectedMail, len(sizes))
		for i, n := range sizes {
			ms[i] = collectedMail{eml: make([]byte, n)}
		}
		return ms
	}
	lens := func(cs [][]collectedMail) []int {
		out := make([]int, len(cs))
		for i, c := range cs {
			out[i] = len(c)
		}
		return out
	}
	tests := []struct {
		name  string
		mails []collectedMail
		want  []int
	}{
		{"empty", nil, []int{}},
		{"by count", mk(1, 1, 1, 1, 1), []int{2, 2, 1}},
		{"by size", mk(4, 4, 4), []int{2, 1}},
		{"oversized mail alone", mk(1, 20, 1), []int{1, 1, 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := lens(chunkMails(tt.mails, 2, 10))
			if len(got) != len(tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("got %v, want %v", got, tt.want)
				}
			}
		})
	}
}
