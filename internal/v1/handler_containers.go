package v1

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"time"

	"github.com/labstack/echo/v4"
)

func (h *Handlers) ValidateContainer(ctx echo.Context, params ValidateContainerParams) error {
	source := params.Source
	reachable, errMsg := checkContainerReachable(ctx.Request().Context(), source)

	resp := ContainerValidationResponse{
		Source:    source,
		Reachable: reachable,
	}
	if errMsg != "" {
		resp.Error = &errMsg
	}

	return ctx.JSON(http.StatusOK, resp)
}

func checkContainerReachable(ctx context.Context, source string) (bool, string) {
	ref, err := parseContainerRef(source)
	if err != nil {
		return false, err.Error()
	}

	url := fmt.Sprintf("https://%s/v2/%s/manifests/%s", ref.registry, ref.repository, ref.tag)

	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("too many redirects")
			}
			return nil
		},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return false, fmt.Sprintf("failed to create request: %s", err)
	}
	req.Header.Set("Accept", "application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json, application/vnd.docker.distribution.manifest.list.v2+json")

	resp, err := client.Do(req)
	if err != nil {
		return false, fmt.Sprintf("failed to reach registry: %s", err)
	}
	defer resp.Body.Close()

	// 401 with Www-Authenticate means the registry is there but needs auth;
	// try an anonymous token exchange for public images.
	if resp.StatusCode == http.StatusUnauthorized {
		token, err := fetchAnonymousToken(ctx, resp, ref)
		if err != nil {
			return false, fmt.Sprintf("container requires authentication: %s", err)
		}
		req2, _ := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
		req2.Header.Set("Accept", "application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json, application/vnd.docker.distribution.manifest.list.v2+json")
		req2.Header.Set("Authorization", "Bearer "+token)
		resp2, err := client.Do(req2)
		if err != nil {
			return false, fmt.Sprintf("failed to reach registry with token: %s", err)
		}
		defer resp2.Body.Close()
		if resp2.StatusCode == http.StatusOK {
			return true, ""
		}
		return false, fmt.Sprintf("container not found (HTTP %d)", resp2.StatusCode)
	}

	if resp.StatusCode == http.StatusOK {
		return true, ""
	}

	return false, fmt.Sprintf("container not found (HTTP %d)", resp.StatusCode)
}
