package registrytags

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestManifestFollowsAnonymousBearerChallenge(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/org/image/manifests/testing":
			if got := r.Header.Get("Authorization"); got == "Bearer public-token" {
				if r.Header.Get("Accept") != manifestAccept {
					t.Error("authenticated retry lost manifest Accept header")
				}
				w.Header().Set("Docker-Content-Digest", "sha256:example")
				_, _ = fmt.Fprint(w, "{}")
				return
			} else if got != "" {
				t.Errorf("unexpected manifest authorization: %q", got)
			}
			w.Header().Set("WWW-Authenticate", `Basic realm="other", bEaReR realm="https://`+r.Host+`/v2/token?existing=a,b", service="container_registry", scope="*"`)
			w.WriteHeader(http.StatusUnauthorized)
		case "/v2/token":
			q := r.URL.Query()
			if q.Get("service") != "container_registry" || q.Get("scope") != "repository:org/image:pull" || q.Get("existing") != "a,b" {
				t.Errorf("unexpected token query: %v", q)
			}
			if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
				t.Error("token request carried credentials")
			}
			_, _ = fmt.Fprint(w, `{"access_token":"public-token"}`)
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := &Client{HTTP: server.Client()}
	tag, err := client.Manifest(t.Context(), strings.TrimPrefix(server.URL, "https://")+"/org/image", "testing")
	if err != nil || tag.Digest != "sha256:example" {
		t.Fatalf("Manifest = %+v, %v", tag, err)
	}
}

func TestManifestReportsAnonymousTokenFailures(t *testing.T) {
	for _, tc := range []struct {
		name, realm, want string
		tokenHandler      http.HandlerFunc
	}{
		{name: "missing challenge", want: "did not advertise"},
		{name: "insecure realm", realm: "http://example.test/token", want: "invalid HTTPS"},
		{name: "userinfo", realm: "https://user:pass@example.test/token", want: "invalid HTTPS"},
		{name: "insecure redirect", realm: "LOCAL", want: "unsafe Bearer token redirect", tokenHandler: func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://"+r.Host+"/unexpected", http.StatusFound)
		}},
		{name: "token endpoint refuses", realm: "LOCAL", want: "token endpoint returned HTTP 403", tokenHandler: func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}},
		{name: "empty token", realm: "LOCAL", want: "returned no token", tokenHandler: func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprint(w, "{}")
		}},
		{name: "token rejected", realm: "LOCAL", want: "rejected the anonymous pull token", tokenHandler: func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprint(w, `{"token":"rejected"}`)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v2/org/image/manifests/testing":
					realm := tc.realm
					if realm == "LOCAL" {
						realm = "https://" + r.Host + "/v2/token"
					}
					if realm != "" {
						w.Header().Set("WWW-Authenticate", `Bearer realm="`+realm+`"`)
					}
					w.WriteHeader(http.StatusUnauthorized)
				case "/v2/token":
					if tc.tokenHandler != nil {
						tc.tokenHandler(w, r)
						return
					}
					fallthrough
				default:
					t.Errorf("unexpected request: %s", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			client := &Client{HTTP: server.Client()}
			_, err := client.Manifest(t.Context(), strings.TrimPrefix(server.URL, "https://")+"/org/image", "testing")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Manifest error = %v, want %q", err, tc.want)
			}
		})
	}
}
