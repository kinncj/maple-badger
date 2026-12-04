package github

import (
	"context"
	"errors"
	"strings"
	"testing"
)

const sample = `{"data":{
 "viewer":{"pullRequests":{"nodes":[
  {"number":1,"title":"Fix login","url":"u1","repository":{"name":"web"},"reviewDecision":"","commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"FAILURE"}}}]}},
  {"number":2,"title":"Add cache","url":"u2","repository":{"name":"api"},"reviewDecision":"APPROVED","commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"SUCCESS"}}}]}},
  {"number":3,"title":"WIP","url":"u3","repository":{"name":"api"},"isDraft":true,"commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"FAILURE"}}}]}},
  {"number":4,"title":"Docs","url":"u4","repository":{"name":"api"},"reviewDecision":"REVIEW_REQUIRED","commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"SUCCESS"}}}]}},
  {"number":5,"title":"Bump","url":"u5","repository":{"name":"api"},"commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"PENDING"}}}]}}
 ]}},
 "search":{"nodes":[{"number":9,"title":" Refactor auth ","url":"u9","repository":{"name":"core"},"author":{"login":"mona"}},{}]}
}}`

func TestScanKeepsOnlyPRsThatNeedAGlance(t *testing.T) {
	var args []string
	run := func(_ context.Context, a ...string) ([]byte, error) { args = a; return []byte(sample), nil }
	list, err := Scan(context.Background(), run)
	if err != nil {
		t.Fatal(err)
	}
	if args[0] != "api" || args[1] != "graphql" {
		t.Fatalf("args = %v", args)
	}
	var got []string
	for _, s := range list {
		got = append(got, s.Agent+"|"+s.State+"|"+s.Text)
	}
	want := []string{
		"core#9|blocked|Review for @mona: Refactor auth",
		"web#1|blocked|Checks failing: Fix login",
		"api#2|done|Ready to merge: Add cache",
		"api#5|working|Checks running: Bump",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if list[0].Key != "github:u9" {
		t.Fatalf("key = %s", list[0].Key)
	}
}

func TestScanReportsGraphQLAndCLIErrors(t *testing.T) {
	gql := func(context.Context, ...string) ([]byte, error) {
		return []byte(`{"errors":[{"message":"bad credentials"}]}`), nil
	}
	if _, err := Scan(context.Background(), gql); err == nil || !strings.Contains(err.Error(), "bad credentials") {
		t.Fatalf("err = %v", err)
	}
	missing := func(context.Context, ...string) ([]byte, error) { return nil, ErrNoGH }
	if _, err := Scan(context.Background(), missing); !errors.Is(err, ErrNoGH) {
		t.Fatalf("err = %v", err)
	}
}
