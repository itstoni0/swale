package scan_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/itstoni0/swale/internal/discover/s3"
	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/scan"
)

// s3Source returns the default S3 source with a fixed discoverer.
// The test thus uses the real Types and Global lists of the source.
func s3Source(t *testing.T, resources ...inventory.Resource) scan.Source {
	t.Helper()
	for _, src := range scan.DefaultSources() {
		if src.Name == "s3" {
			src.Read = fixed(resources...)
			return src
		}
	}
	t.Fatal("the default sources have no s3 source")
	return scan.Source{}
}

// bucketIn returns a bucket in one Region of the test account.
func bucketIn(id, inRegion string) inventory.Resource {
	return inventory.Resource{Type: s3.TypeBucket, ID: id, Account: account, Region: inRegion, Managed: inventory.StatusUnknown}
}

// accountBlock returns the account public access block as S3 discovery returns it.
func accountBlock(blockPolicy string) inventory.Resource {
	return inventory.Resource{
		Type: s3.TypeAccountPublicAccessBlock, ID: account, Account: account, Managed: inventory.StatusUnknown,
		Attributes: map[string]string{
			"public_access_block":     "true",
			"block_public_acls":       "true",
			"ignore_public_acls":      "true",
			"block_public_policy":     blockPolicy,
			"restrict_public_buckets": "true",
		},
	}
}

func TestAccountBlockKeepsOneVersionAcrossRegions(t *testing.T) {
	st := openStore(t)
	blockID := s3.TypeAccountPublicAccessBlock + "/" + account
	first := mustRun(t, requestIn(st, region, firstTime, s3Source(t, bucketIn("logs-eu", region), accountBlock("true"))))
	if strings.Join(first.Added, ",") != blockID+",aws_s3_bucket/logs-eu" {
		t.Fatalf("first summary = %+v", first)
	}

	// The second Region has another bucket and the same account block.
	second := mustRun(t, requestIn(st, otherRegion, firstTime.Add(time.Hour), s3Source(t, bucketIn("logs-us", otherRegion), accountBlock("true"))))
	if strings.Join(second.Added, ",") != "aws_s3_bucket/logs-us" || len(second.Changed)+len(second.Removed) != 0 || second.Unchanged != 1 {
		t.Fatalf("second summary = %+v", second)
	}
	if got := ids(t, st); strings.Join(got, ",") != blockID+",aws_s3_bucket/logs-eu,aws_s3_bucket/logs-us" {
		t.Fatalf("current = %v", got)
	}
	recs := history(t, st, blockID)
	if len(recs) != 1 || recs[0].Resource.Region != "" || recs[0].Resource.Account != account {
		t.Fatalf("history = %+v", recs)
	}

	// A change to the account block appends one version, from any Region.
	third := mustRun(t, requestIn(st, otherRegion, firstTime.Add(2*time.Hour), s3Source(t, bucketIn("logs-us", otherRegion), accountBlock("false"))))
	if strings.Join(third.Changed, ",") != blockID || len(third.Removed) != 0 {
		t.Fatalf("third summary = %+v", third)
	}
	fourth := mustRun(t, requestIn(st, region, firstTime.Add(3*time.Hour), s3Source(t, bucketIn("logs-eu", region), accountBlock("false"))))
	if fourth.Unchanged != 2 || len(fourth.Added)+len(fourth.Changed)+len(fourth.Removed) != 0 {
		t.Fatalf("fourth summary = %+v", fourth)
	}
	if recs := history(t, st, blockID); len(recs) != 2 {
		t.Fatalf("history = %+v", recs)
	}
}

func TestFailedS3ReadInAnotherRegionKeepsTheAccountBlock(t *testing.T) {
	st := openStore(t)
	mustRun(t, requestIn(st, region, firstTime, s3Source(t, accountBlock("true"))))
	broken := s3Source(t)
	broken.Read = failing(boom)
	summary, _ := scan.Run(context.Background(), requestIn(st, otherRegion, firstTime.Add(time.Hour), broken))
	if len(summary.Removed) != 0 {
		t.Fatalf("summary = %+v", summary)
	}
	if got := ids(t, st); strings.Join(got, ",") != s3.TypeAccountPublicAccessBlock+"/"+account {
		t.Fatalf("current = %v", got)
	}
}
