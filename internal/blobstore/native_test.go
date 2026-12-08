package blobstore

import (
	"strings"
	"testing"

	"github.com/kopia/kopia/repo/blob/s3"

	"github.com/huanfeng/wind-filesync/internal/endpoint"
)

func TestS3OptionsFor(t *testing.T) {
	creds := map[string]string{"access_key_id": "AK", "secret_access_key": "SK"}
	cases := []struct {
		name string
		e    endpoint.Endpoint
		sub  string
		want s3.Options
	}{
		{
			name: "http endpoint with prefix and sub",
			e: endpoint.Endpoint{Kind: endpoint.KindS3, Path: "bkt/a/b",
				Params: map[string]string{"endpoint": "http://127.0.0.1:19000", "region": "us-east-1"}, Secrets: creds},
			sub: "repo",
			want: s3.Options{BucketName: "bkt", Prefix: "a/b/repo/", Endpoint: "127.0.0.1:19000", DoNotUseTLS: true,
				Region: "us-east-1", AccessKeyID: "AK", SecretAccessKey: "SK"},
		},
		{
			name: "https endpoint, bucket only, no sub",
			e: endpoint.Endpoint{Kind: endpoint.KindS3, Path: "bkt",
				Params: map[string]string{"endpoint": "https://minio.example.com/"}, Secrets: creds},
			want: s3.Options{BucketName: "bkt", Endpoint: "minio.example.com", AccessKeyID: "AK", SecretAccessKey: "SK"},
		},
		{
			name: "no endpoint defaults to AWS",
			e:    endpoint.Endpoint{Kind: endpoint.KindS3, Path: "/bkt/", Params: map[string]string{"region": "eu-west-1"}, Secrets: creds},
			sub:  "r",
			want: s3.Options{BucketName: "bkt", Prefix: "r/", Endpoint: "s3.amazonaws.com", Region: "eu-west-1",
				AccessKeyID: "AK", SecretAccessKey: "SK"},
		},
		{
			name: "bare host endpoint uses TLS",
			e:    endpoint.Endpoint{Kind: endpoint.KindS3, Path: "bkt", Params: map[string]string{"endpoint": "s3.local:9000"}, Secrets: creds},
			want: s3.Options{BucketName: "bkt", Endpoint: "s3.local:9000", AccessKeyID: "AK", SecretAccessKey: "SK"},
		},
		{
			name: "access key falls back to params",
			e: endpoint.Endpoint{Kind: endpoint.KindS3, Path: "bkt",
				Params:  map[string]string{"access_key_id": "AKP"},
				Secrets: map[string]string{"secret_access_key": "SK"}},
			want: s3.Options{BucketName: "bkt", Endpoint: "s3.amazonaws.com", AccessKeyID: "AKP", SecretAccessKey: "SK"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := s3OptionsFor(c.e, c.sub)
			if err != nil {
				t.Fatalf("s3OptionsFor: %v", err)
			}
			if got.BucketName != c.want.BucketName || got.Prefix != c.want.Prefix || got.Endpoint != c.want.Endpoint ||
				got.DoNotUseTLS != c.want.DoNotUseTLS || got.Region != c.want.Region ||
				got.AccessKeyID != c.want.AccessKeyID || got.SecretAccessKey != c.want.SecretAccessKey {
				t.Fatalf("s3OptionsFor = %+v\nwant %+v", got, c.want)
			}
		})
	}
}

func TestS3OptionsFor_Errors(t *testing.T) {
	for _, e := range []endpoint.Endpoint{
		{Name: "nobucket", Kind: endpoint.KindS3, Path: ""},
		{Name: "badscheme", Kind: endpoint.KindS3, Path: "b", Params: map[string]string{"endpoint": "ftp://x"}},
		{Name: "nohost", Kind: endpoint.KindS3, Path: "b", Params: map[string]string{"endpoint": "http://"}},
	} {
		if _, err := s3OptionsFor(e, ""); err == nil || !strings.Contains(err.Error(), e.Name) {
			t.Errorf("%s: err = %v", e.Name, err)
		}
	}
}
