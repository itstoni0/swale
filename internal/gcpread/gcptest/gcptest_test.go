package gcptest_test

import (
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/itstoni0/swale/internal/gcpread/gcptest"
)

func TestTransportKeepsTheHost(t *testing.T) {
	transport := gcptest.Transport(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, r.Host, r.URL.Path)
	}))
	resp, err := (&http.Client{Transport: transport}).Get("https://api.example.com/v1/items")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || string(data) != "api.example.com/v1/items" {
		t.Fatalf("answer = %q, %v", data, err)
	}
}
