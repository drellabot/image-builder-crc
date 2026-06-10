package v1

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type containerRef struct {
	registry   string
	repository string
	tag        string
}

func parseContainerRef(source string) (containerRef, error) {
	ref := containerRef{tag: "latest"}

	// Split off tag or digest
	if at := strings.LastIndex(source, "@"); at != -1 {
		ref.tag = source[at+1:]
		source = source[:at]
	} else if colon := strings.LastIndex(source, ":"); colon != -1 {
		rest := source[colon+1:]
		if !strings.Contains(rest, "/") {
			ref.tag = rest
			source = source[:colon]
		}
	}

	parts := strings.SplitN(source, "/", 2)
	if len(parts) < 2 {
		return ref, fmt.Errorf("invalid container reference: missing registry or repository")
	}

	ref.registry = parts[0]
	ref.repository = parts[1]

	// docker.io uses registry-1.docker.io for API calls
	if ref.registry == "docker.io" {
		ref.registry = "registry-1.docker.io"
		if !strings.Contains(ref.repository, "/") {
			ref.repository = "library/" + ref.repository
		}
	}

	return ref, nil
}

// fetchAnonymousToken performs an anonymous token exchange using the
// Www-Authenticate challenge from the registry's 401 response.
func fetchAnonymousToken(ctx context.Context, resp *http.Response, ref containerRef) (string, error) {
	challenge := resp.Header.Get("Www-Authenticate")
	if challenge == "" {
		return "", fmt.Errorf("no Www-Authenticate header in 401 response")
	}

	realm, service, scope := parseWwwAuthenticate(challenge, ref)
	if realm == "" {
		return "", fmt.Errorf("could not parse Www-Authenticate challenge")
	}

	tokenURL := fmt.Sprintf("%s?service=%s&scope=%s", realm, service, scope)
	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tokenURL, nil)
	if err != nil {
		return "", err
	}

	tokenResp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to fetch token: %s", err)
	}
	defer tokenResp.Body.Close()

	if tokenResp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token endpoint returned HTTP %d", tokenResp.StatusCode)
	}

	var tokenData struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(tokenResp.Body).Decode(&tokenData); err != nil {
		return "", fmt.Errorf("failed to decode token response: %s", err)
	}

	token := tokenData.Token
	if token == "" {
		token = tokenData.AccessToken
	}
	if token == "" {
		return "", fmt.Errorf("empty token in response")
	}

	return token, nil
}

func parseWwwAuthenticate(header string, ref containerRef) (realm, service, scope string) {
	// Parse: Bearer realm="...",service="...",scope="..."
	header = strings.TrimPrefix(header, "Bearer ")
	parts := strings.Split(header, ",")
	for _, part := range parts {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		val := strings.Trim(kv[1], "\"")
		switch kv[0] {
		case "realm":
			realm = val
		case "service":
			service = val
		case "scope":
			scope = val
		}
	}

	if scope == "" {
		scope = fmt.Sprintf("repository:%s:pull", ref.repository)
	}

	return realm, service, scope
}
