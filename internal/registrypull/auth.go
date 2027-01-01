// Package registrypull handles anonymous reads from OCI registries.
package registrypull

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Do retries a registry read once with an anonymous token. The caller owns
// the token and reuses it only for reads from the same registry and repository.
func Do(client *http.Client, request *http.Request, repository string, token *string) (*http.Response, error) {
	send := func() (*http.Response, error) {
		req := request.Clone(request.Context())
		if *token != "" {
			req.Header.Set("Authorization", "Bearer "+*token)
		}
		return client.Do(req)
	}
	response, err := send()
	if err != nil || response.StatusCode != http.StatusUnauthorized {
		return response, err
	}
	challenges := response.Header.Values("WWW-Authenticate")
	_ = response.Body.Close()

	*token, err = pullToken(client, request.Context(), challenges, repository)
	if err != nil {
		return nil, fmt.Errorf("obtaining an anonymous registry pull token: %w", err)
	}
	response, err = send()
	if err == nil && response.StatusCode == http.StatusUnauthorized {
		_ = response.Body.Close()
		return nil, errors.New("registry rejected the anonymous pull token (401 Unauthorized)")
	}
	return response, err
}

// A comma separates challenge parameters or whole challenges, except inside
// a quoted string. Parse each field in order so parameters from another
// authentication scheme cannot supply the Bearer realm.
var challengeField = regexp.MustCompile(`^((?:[^",]|"(?:[^"\\]|\\.)*")+)(?:,|$)`)
var authParam = regexp.MustCompile(`^([\w-]+)[ \t]*=[ \t]*(?:"((?:[^"\\]|\\.)*)"|([^ \t"]+))$`)
var quotedPair = regexp.MustCompile(`\\(.)`)

func bearerRealm(headers []string) (realm, service string) {
	for _, header := range headers {
		bearer := false
		for header != "" {
			match := challengeField.FindStringSubmatch(header)
			if match == nil {
				break
			}
			header = strings.TrimSpace(header[len(match[0]):])
			field := strings.TrimSpace(match[1])
			param := authParam.FindStringSubmatch(field)
			if param == nil {
				if realm != "" {
					return realm, service
				}
				scheme, rest := field, ""
				if space := strings.IndexAny(field, " \t"); space >= 0 {
					scheme, rest = field[:space], field[space:]
				}
				bearer = strings.EqualFold(scheme, "Bearer")
				service = ""
				param = authParam.FindStringSubmatch(strings.TrimSpace(rest))
			}
			if !bearer || param == nil {
				continue
			}
			value := cmp.Or(param[3], quotedPair.ReplaceAllString(param[2], "$1"))
			switch strings.ToLower(param[1]) {
			case "realm":
				realm = value
			case "service":
				service = value
			}
		}
		if realm != "" {
			return realm, service
		}
	}
	return "", ""
}

func pullToken(httpClient *http.Client, ctx context.Context, challenges []string, repository string) (string, error) {
	realm, service := bearerRealm(challenges)
	if realm == "" {
		return "", errors.New("registry did not advertise a Bearer token endpoint")
	}
	endpoint, err := url.Parse(realm)
	if err != nil || !anonymousHTTPS(endpoint) {
		return "", errors.New("registry advertised an invalid HTTPS Bearer token endpoint")
	}
	query := endpoint.Query()
	query.Set("scope", "repository:"+repository+":pull")
	if service != "" {
		query.Set("service", service)
	}
	endpoint.RawQuery = query.Encode()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return "", errors.New("could not construct the Bearer token request")
	}
	client := *httpClient
	client.Jar = nil
	checkRedirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !anonymousHTTPS(req.URL) || len(via) >= 10 {
			return errors.New("refusing unsafe Bearer token redirect")
		}
		if checkRedirect != nil {
			return checkRedirect(req, via)
		}
		return nil
	}
	response, err := client.Do(request)
	if err != nil {
		// Avoid echoing the registry-supplied URL and its query in logs.
		var requestErr *url.Error
		if errors.As(err, &requestErr) {
			err = requestErr.Err
		}
		return "", err
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token endpoint returned HTTP %d", response.StatusCode)
	}
	var body struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&body); err != nil {
		return "", errors.New("token endpoint returned an unreadable response")
	}
	token := cmp.Or(body.Token, body.AccessToken)
	if token == "" {
		return "", errors.New("token endpoint returned no token")
	}
	return token, nil
}

func anonymousHTTPS(endpoint *url.URL) bool {
	return endpoint.Scheme == "https" && endpoint.Hostname() != "" && endpoint.User == nil
}
