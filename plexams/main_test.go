package plexams

import (
	"fmt"
	"os"
	"testing"
	"time"
)

// TestMain pins time.Local to Europe/Berlin for the whole package, as main.go does in
// production. Without it the tests depend on the machine's zone: green on a developer
// machine in Berlin, red in CI, which runs in UTC.
func TestMain(m *testing.M) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		fmt.Fprintln(os.Stderr, "no time zone data for Europe/Berlin:", err)
		os.Exit(1)
	}
	time.Local = loc
	os.Exit(m.Run())
}
