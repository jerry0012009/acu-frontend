package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const RuntimeLatestReleaseURL = "https://github.com/jerry0012009/acu-runtime/releases/latest"
const RuntimeDownloadProxy = "https://gh-proxy.com/"

var RuntimeOSSBaseURL = "https://acu-runtime-releases.oss-cn-beijing.aliyuncs.com/acu-runtime/"

const runtimeOSSProbeTimeout = 3 * time.Second

type RuntimeRelease struct {
	Version   string            `json:"version"`
	Downloads map[string]string `json:"downloads"`
}

type runtimeReleaseCache struct {
	sync.Mutex
	release   RuntimeRelease
	err       error
	expiresAt time.Time
}

var latestRuntimeRelease runtimeReleaseCache
var runtimeReleaseClient = &http.Client{Timeout: 8 * time.Second}
var runtimeReleaseTag = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)

func GetLatestRuntimeRelease(ctx context.Context) (RuntimeRelease, error) {
	return latestRuntimeRelease.get(ctx, runtimeReleaseClient,
		"https://api.github.com/repos/jerry0012009/acu-runtime/releases/latest", time.Now())
}

func (cache *runtimeReleaseCache) get(ctx context.Context, client *http.Client, releaseURL string, now time.Time) (RuntimeRelease, error) {
	cache.Lock()
	defer cache.Unlock()
	if now.Before(cache.expiresAt) {
		return cache.release, cache.err
	}
	cache.release, cache.err = fetchRuntimeRelease(ctx, client, releaseURL)
	cache.expiresAt = now.Add(5 * time.Minute)
	if cache.err != nil {
		// Never silently offer an expired installer as the latest release.
		cache.release = RuntimeRelease{}
		cache.expiresAt = now.Add(time.Minute)
	}
	return cache.release, cache.err
}

func fetchRuntimeRelease(ctx context.Context, client *http.Client, releaseURL string) (RuntimeRelease, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releaseURL, nil)
	if err != nil {
		return RuntimeRelease{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "acu-frontend")
	resp, err := client.Do(req)
	if err != nil {
		return RuntimeRelease{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return RuntimeRelease{}, fmt.Errorf("runtime release lookup failed: status=%d", resp.StatusCode)
	}
	var payload struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name  string `json:"name"`
			State string `json:"state"`
			URL   string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := common.DecodeJson(io.LimitReader(resp.Body, 2<<20), &payload); err != nil {
		return RuntimeRelease{}, err
	}
	if payload.Draft || payload.Prerelease || !runtimeReleaseTag.MatchString(payload.Tag) {
		return RuntimeRelease{}, fmt.Errorf("invalid stable runtime release")
	}
	release := RuntimeRelease{Version: strings.TrimPrefix(payload.Tag, "v"), Downloads: make(map[string]string)}
	type runtimeAsset struct {
		platform string
		name     string
		github   string
		oss      string
	}
	assets := make([]runtimeAsset, 0, 3)
	for platform, suffix := range map[string]string{
		"windows":   "windows-amd64-Setup.exe",
		"mac-arm":   "macos-arm64.dmg",
		"mac-intel": "macos-amd64.dmg",
	} {
		name := "ACU-Runtime-" + release.Version + "-" + suffix
		expectedURL := "https://github.com/jerry0012009/acu-runtime/releases/download/" + payload.Tag + "/" + name
		for _, asset := range payload.Assets {
			if asset.Name == name && asset.State == "uploaded" && asset.URL == expectedURL {
				assets = append(assets, runtimeAsset{
					platform: platform,
					name:     name,
					github:   asset.URL,
					oss:      strings.TrimRight(RuntimeOSSBaseURL, "/") + "/v" + release.Version + "/" + name,
				})
				break
			}
		}
	}

	// Probe all available assets concurrently so a slow or unavailable OSS object
	// cannot add one timeout per platform to the release lookup.
	type probeResult struct {
		platform  string
		oss       string
		available bool
	}
	results := make(chan probeResult, len(assets))
	for _, asset := range assets {
		go func(asset runtimeAsset) {
			results <- probeResult{platform: asset.platform, oss: asset.oss, available: runtimeOSSAvailable(ctx, client, asset.oss)}
		}(asset)
	}
	for range assets {
		result := <-results
		if result.available {
			release.Downloads[result.platform] = result.oss
			continue
		}
		for _, asset := range assets {
			if asset.platform == result.platform {
				release.Downloads[result.platform] = RuntimeDownloadProxy + asset.github
				break
			}
		}
	}
	return release, nil
}

func runtimeOSSAvailable(ctx context.Context, client *http.Client, downloadURL string) bool {
	probeCtx, cancel := context.WithTimeout(ctx, runtimeOSSProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodHead, downloadURL, nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK && resp.ContentLength > 0
}

func RuntimeGitHubDownload(download string) string {
	if strings.HasPrefix(download, RuntimeDownloadProxy) {
		return strings.TrimPrefix(download, RuntimeDownloadProxy)
	}
	ossBaseURL := strings.TrimRight(RuntimeOSSBaseURL, "/") + "/"
	if strings.HasPrefix(download, ossBaseURL) {
		return "https://github.com/jerry0012009/acu-runtime/releases/download/" + strings.TrimPrefix(download, ossBaseURL)
	}
	return download
}
