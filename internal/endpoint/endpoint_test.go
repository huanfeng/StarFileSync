package endpoint

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestEndpoint_Validate(t *testing.T) {
	cases := []struct {
		name    string
		e       Endpoint
		wantErr bool
	}{
		{"local abs", Endpoint{Name: "a", Kind: KindLocal, Path: "/data/x"}, false},
		{"local relative", Endpoint{Name: "a", Kind: KindLocal, Path: "data/x"}, true},
		{"s3 ok", Endpoint{Name: "a", Kind: KindS3, Path: "bucket/prefix"}, false},
		{"s3 no bucket", Endpoint{Name: "a", Kind: KindS3, Path: ""}, true},
		{"s3 empty bucket", Endpoint{Name: "a", Kind: KindS3, Path: "/prefix"}, true},
		{"unknown kind", Endpoint{Name: "a", Kind: "ftp", Path: "/x"}, true},
		{"no name", Endpoint{Kind: KindLocal, Path: "/x"}, true},
	}
	for _, c := range cases {
		err := c.e.Validate()
		if (err != nil) != c.wantErr {
			t.Errorf("%s: err=%v wantErr=%v", c.name, err, c.wantErr)
		}
	}
}

func TestEndpoint_RedactedJSON(t *testing.T) {
	e := Endpoint{
		ID: "1", Name: "dav", Kind: KindWebDAV, Path: "/b",
		Params:  map[string]string{"url": "https://x", "user": "u"},
		Secrets: map[string]string{"pass": "hunter2", "empty": ""},
	}
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "hunter2") {
		t.Fatalf("json leaks secret: %s", b)
	}
	r := e.Redacted()
	if r["pass"] != "******" {
		t.Errorf("pass = %v", r["pass"])
	}
	if r["empty"] != "" {
		t.Errorf("empty = %v", r["empty"])
	}
	if r["url"] != "https://x" {
		t.Errorf("url = %v", r["url"])
	}
}
