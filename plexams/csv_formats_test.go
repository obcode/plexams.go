package plexams

import "testing"

// Every dataset needs an example row of the right length, or the GUI shows a row that
// does not fit the header.
func TestCSVFormats(t *testing.T) {
	p := &Plexams{}
	formats := p.CSVFormats()
	if len(formats) != len(csvDatasetOrder)+1 {
		t.Fatalf("want %d formats, got %d", len(csvDatasetOrder)+1, len(formats))
	}
	for _, f := range formats {
		if len(f.Columns) == 0 {
			t.Errorf("%s: no columns", f.Name)
		}
		if len(f.Example) != len(f.Columns) {
			t.Errorf("%s: example has %d cells, header %d", f.Name, len(f.Example), len(f.Columns))
		}
		if f.Title == "" || f.Delimiter == "" {
			t.Errorf("%s: title or delimiter missing", f.Name)
		}
	}
	if last := formats[len(formats)-1]; last.Name != jointExamListFormat || last.Columns[0] != "Nr" {
		t.Errorf("last format should be the faculty exam list, got %s %v", last.Name, last.Columns)
	}
}

// The example rows must pass the dataset's own header check when written as a file.
func TestCSVExamplesDecode(t *testing.T) {
	p := &Plexams{}
	for name, ds := range p.csvDatasets() {
		data, err := encodeCSV(ds.Header, [][]string{csvExamples[name]})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		rows, err := decodeCSV(data, ds.Header)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if len(rows) != 1 {
			t.Errorf("%s: want 1 row, got %d", name, len(rows))
		}
	}
}
