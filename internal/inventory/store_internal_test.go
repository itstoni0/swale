package inventory

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// These tests replace package variables.
// Do not call t.Parallel in this file.

type failWrite struct{}

func (failWrite) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

func (failWrite) Sync() error { return nil }

func (failWrite) Close() error { return nil }

type failSync struct{}

func (failSync) Write(p []byte) (int, error) { return len(p), nil }

func (failSync) Sync() error { return errors.New("sync failed") }

func (failSync) Close() error { return nil }

type failClose struct{}

func (failClose) Write(p []byte) (int, error) { return len(p), nil }

func (failClose) Sync() error { return nil }

func (failClose) Close() error { return errors.New("close failed") }

func sampleChange() Change {
	return Change{
		Resource: Resource{
			Type:    "aws_vpc",
			ID:      "vpc-0a1b2c3d",
			Account: "111122223333",
			Region:  "eu-west-1",
			Managed: StatusManaged,
		},
		Author: "swale",
		Reason: "startup full load",
		Source: SourceStartupDiscovery,
		Time:   time.Date(2026, 12, 4, 21, 15, 0, 0, time.UTC),
	}
}

func TestPutReturnsEncodeError(t *testing.T) {
	origMarshal := marshalVersion
	origAppend := openAppend
	t.Cleanup(func() {
		marshalVersion = origMarshal
		openAppend = origAppend
	})
	marshalVersion = func(versionLine) ([]byte, error) {
		return nil, errors.New("encode failed")
	}
	openAppend = func(string) (syncFile, error) {
		t.Errorf("append ran after an encode error")
		return failWrite{}, nil
	}

	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	rec, added, err := st.Put(context.Background(), sampleChange())
	if err == nil || added || rec.ID != "" || rec.Version.Number != 0 {
		t.Fatalf("Put: record %#v added %v error %v", rec, added, err)
	}
	if !strings.Contains(err.Error(), "encode failed") {
		t.Fatalf("Put: error %q", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("store has %d files, want 0", len(entries))
	}
}

func TestPutReturnsWriteError(t *testing.T) {
	orig := openAppend
	t.Cleanup(func() { openAppend = orig })
	openAppend = func(string) (syncFile, error) {
		return failWrite{}, nil
	}

	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, added, err := st.Put(context.Background(), sampleChange())
	if err == nil || added {
		t.Fatalf("Put: added %v error %v", added, err)
	}
	if !strings.Contains(err.Error(), "write failed") {
		t.Fatalf("Put: error %q", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("store has %d files, want 0", len(entries))
	}
}

func TestPutReturnsSyncError(t *testing.T) {
	orig := openAppend
	t.Cleanup(func() { openAppend = orig })
	openAppend = func(string) (syncFile, error) {
		return failSync{}, nil
	}

	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, added, err := st.Put(context.Background(), sampleChange())
	if err == nil || added {
		t.Fatalf("Put: added %v error %v", added, err)
	}
	if !strings.Contains(err.Error(), "sync failed") {
		t.Fatalf("Put: error %q", err)
	}
}

func TestPutReturnsCloseError(t *testing.T) {
	orig := openAppend
	t.Cleanup(func() { openAppend = orig })
	openAppend = func(string) (syncFile, error) {
		return failClose{}, nil
	}

	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, added, err := st.Put(context.Background(), sampleChange())
	if err == nil || added {
		t.Fatalf("Put: added %v error %v", added, err)
	}
	if !strings.Contains(err.Error(), "close failed") {
		t.Fatalf("Put: error %q", err)
	}
}

func TestCompareLinksOrder(t *testing.T) {
	memberSubnet := Link{Relation: "member_of", TargetType: "aws_subnet", TargetID: "subnet-1"}
	memberVPC := Link{Relation: "member_of", TargetType: "aws_vpc", TargetID: "vpc-1"}
	memberSubnetLater := Link{Relation: "member_of", TargetType: "aws_subnet", TargetID: "subnet-2"}
	uses := Link{Relation: "uses", TargetType: "aws_vpc", TargetID: "vpc-1"}

	if compareLinks(memberSubnet, uses) >= 0 {
		t.Fatal("member_of is not before uses")
	}
	if compareLinks(uses, memberSubnet) <= 0 {
		t.Fatal("uses is not after member_of")
	}
	if compareLinks(memberSubnet, memberVPC) >= 0 {
		t.Fatal("aws_subnet is not before aws_vpc")
	}
	if compareLinks(memberSubnet, memberSubnetLater) >= 0 {
		t.Fatal("subnet-1 is not before subnet-2")
	}
	if compareLinks(memberSubnet, memberSubnet) != 0 {
		t.Fatal("equal links do not compare as equal")
	}
}

func TestSecretName(t *testing.T) {
	cases := map[string]bool{
		"":                  false,
		"   ":               false,
		"___":               false,
		"cidr_block":        false,
		"PASSWORD":          true,
		"master_password":   true,
		"master-password":   true,
		"session.token":     true,
		"user_secret":       true,
		"passphrase":        true,
		"credential":        true,
		"credentials":       true,
		"session_token":     true,
		"session token":     true,
		"private":           false,
		"private_id":        false,
		"private_key":       true,
		"private_key_data":  true,
		"privatekey":        true,
		"access":            false,
		"my_access":         false,
		"access_id":         false,
		"access_key_id":     true,
		"ACCESS_KEY_ID":     true,
		"Access_Key_Id":     true,
		"aws_access_key_id": true,
		"AWS_ACCESS_KEY_ID": true,
		"aws-access-key-id": true,
		"aws.access.key.id": true,
		"access key id":     true,
		"AccessKeyId":       true,
		"accessKeyID":       true,
		"accesskeyid":       true,
		"awsaccesskeyid":    true,
		"access_key_id_ref": false,
		"access_key_ids":    false,
		"access_key_idle":   false,
		"key_id":            false,
		"kms_key_id":        false,
		"KmsKeyId":          false,
		"access_id_key":     false,
		"access_key":        true,
		"accesskey":         true,
		"secret_access_key": true,
	}
	for name, want := range cases {
		if got := SecretName(name); got != want {
			t.Errorf("SecretName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestRemoveReturnsWriteError(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rec, _, err := st.Put(context.Background(), sampleChange())
	if err != nil {
		t.Fatal(err)
	}
	orig := openAppend
	t.Cleanup(func() { openAppend = orig })
	openAppend = func(string) (syncFile, error) { return failWrite{}, nil }
	_, added, err := st.Remove(context.Background(), Removal{ID: rec.ID, Author: "swale", Reason: "gone", Source: SourcePoll})
	if err == nil || added {
		t.Fatalf("Remove = %v, %v", added, err)
	}
}
