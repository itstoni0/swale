package watch_test

import (
	"errors"

	"github.com/itstoni0/swale/internal/scan"
)

func scanSummary(added ...string) scan.Summary {
	return scan.Summary{Source: "poll", Added: added}
}

func errString(s string) error { return errors.New(s) }
