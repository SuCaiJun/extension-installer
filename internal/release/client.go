package release

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"steam-buff-extension-installer/internal/model"
)

const DefaultBaseURL = "https://steam-buff.sucaijun.com/extension-installer/api.php"
const requestUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/152.0.0.0 Safari/537.36"
const maxInstallerBytes = 64 << 10

type Client struct {
	BaseURL    string
	HTTPClient *http.Client
	MaxBytes   int64
}

func NewClient(baseURL string, httpClient *http.Client) (*Client, error) {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	u, err := url.Parse(baseURL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("发布接口必须使用 HTTPS：%q", baseURL)
	}
	if httpClient == nil {
		httpClient = NewHTTPClient()
	}
	client := *httpClient
	redirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || req.URL.Host == "" {
			return fmt.Errorf("发布请求重定向到了非 HTTPS 地址")
		}
		if redirect != nil {
			return redirect(req, via)
		}
		if len(via) >= 10 {
			return fmt.Errorf("发布请求超过 HTTP 默认重定向次数")
		}
		return nil
	}
	return &Client{BaseURL: baseURL, HTTPClient: &client, MaxBytes: 256 << 20}, nil
}

func (c *Client) FetchManifest(ctx context.Context) (model.ReleaseManifest, error) {
	var manifest model.ReleaseManifest
	ctx, cancel := withTimeout(ctx, ManifestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"?action=manifest", nil)
	if err != nil {
		return manifest, err
	}
	req.Header.Set("User-Agent", requestUserAgent)
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return manifest, fmt.Errorf("请求发布清单失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return manifest, apiResponseError(resp, "请求发布清单失败")
	}
	if err := decodeBoundedJSON(resp.Body, c.MaxBytes, &manifest); err != nil {
		return manifest, fmt.Errorf("发布清单无效：%w", err)
	}
	if err := ValidateManifest(manifest); err != nil {
		return manifest, err
	}
	return manifest, nil
}

func (c *Client) FetchInstaller(ctx context.Context) (model.InstallerRelease, error) {
	var info model.InstallerRelease
	ctx, cancel := withTimeout(ctx, ManifestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"?action=installer", nil)
	if err != nil {
		return info, err
	}
	req.Header.Set("User-Agent", requestUserAgent)
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return info, fmt.Errorf("请求安装器版本失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return info, apiResponseError(resp, "请求安装器版本失败")
	}
	max := c.MaxBytes
	if max <= 0 || max > maxInstallerBytes {
		max = maxInstallerBytes
	}
	if err := decodeBoundedJSON(resp.Body, max, &info); err != nil {
		return info, fmt.Errorf("安装器版本信息无效：%w", err)
	}
	if err := ValidateInstallerRelease(info); err != nil {
		return info, err
	}
	return info, nil
}

func (c *Client) Download(ctx context.Context, target model.Target, entry model.ReleaseEntry, dst io.Writer) (int64, error) {
	if !target.Valid() {
		return 0, fmt.Errorf("不支持的安装目标：%q", target)
	}
	downloadURL, err := httpsDownloadURL(entry.Download)
	if err != nil {
		return 0, fmt.Errorf("%s 发布清单下载地址无效：%w", target, err)
	}
	ctx, cancel := withTimeout(ctx, DownloadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", requestUserAgent)
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("下载 %s 包失败：%w", target, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("下载 %s 包失败：HTTP %d", target, resp.StatusCode)
	}
	if resp.ContentLength > c.MaxBytes {
		return 0, fmt.Errorf("%s 包超过大小上限", target)
	}
	reader := io.LimitReader(resp.Body, c.MaxBytes+1)
	n, err := io.Copy(dst, reader)
	if err != nil {
		return n, fmt.Errorf("保存 %s 包失败：%w", target, err)
	}
	if n > c.MaxBytes {
		return n, fmt.Errorf("%s 包超过大小上限", target)
	}
	return n, nil
}

// apiResponseError 只展示发布 API 的错误消息，HTTP 状态对非契约响应仍然有效
func apiResponseError(resp *http.Response, operation string) error {
	status := fmt.Sprintf("%s：HTTP %d", operation, resp.StatusCode)
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if mediaType != "application/json" {
		return fmt.Errorf("%s", status)
	}
	var body struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := decodeBoundedJSON(resp.Body, maxInstallerBytes, &body); err != nil {
		return fmt.Errorf("%s，读取错误详情失败：%w", status, err)
	}
	if message := strings.TrimSpace(body.Error.Message); body.Error.Code == resp.StatusCode && message != "" {
		return fmt.Errorf("%s：%s", status, message)
	}
	return fmt.Errorf("%s", status)
}

func decodeBoundedJSON(r io.Reader, max int64, dst any) error {
	data, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return err
	}
	if int64(len(data)) > max {
		return fmt.Errorf("响应超过大小上限")
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return err
	}
	return nil
}

func ValidateManifest(manifest model.ReleaseManifest) error {
	if manifest.SchemaVersion != 1 {
		return fmt.Errorf("不支持的发布清单版本：%d", manifest.SchemaVersion)
	}
	if manifest.PublishedAt == "" {
		return fmt.Errorf("发布清单缺少 published_at")
	}
	for _, target := range []model.Target{model.TargetChrome, model.TargetEdge} {
		entry, ok := manifest.Latest[target]
		if !ok {
			return fmt.Errorf("发布清单缺少 %s 目标", target)
		}
		if err := validateEntry(target, entry); err != nil {
			return err
		}
	}
	steam, ok := manifest.Latest[model.TargetSteam]
	if !ok || steam.PackageTarget != string(model.TargetChrome) || steam.ExtensionID == "" || steam.Version == "" {
		return fmt.Errorf("发布清单缺少有效的 steam 目标")
	}
	chrome := manifest.Latest[model.TargetChrome]
	if steam.Version != chrome.Version || steam.ExtensionID != chrome.ExtensionID {
		return fmt.Errorf("steam 目标必须复用 chrome 包")
	}
	return nil
}

func validateEntry(target model.Target, entry model.ReleaseEntry) error {
	if entry.Version == "" || entry.ExtensionID == "" || entry.PackageKind != "crx" || entry.SHA256 == "" || entry.Size <= 0 || entry.Download == "" {
		return fmt.Errorf("%s 发布清单字段不完整", target)
	}
	if _, err := ParseVersion(entry.Version); err != nil {
		return fmt.Errorf("%s 发布清单版本无效：%w", target, err)
	}
	if _, err := httpsDownloadURL(entry.Download); err != nil {
		return fmt.Errorf("%s 发布清单下载地址无效：%w", target, err)
	}
	if len(entry.SHA256) != 64 {
		return fmt.Errorf("%s 发布清单 SHA-256 无效", target)
	}
	for _, c := range entry.SHA256 {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return fmt.Errorf("%s 发布清单 SHA-256 无效", target)
		}
	}
	return nil
}

func ValidateInstallerRelease(info model.InstallerRelease) error {
	if info.Version == "" {
		return fmt.Errorf("安装器版本信息缺少 version")
	}
	if _, err := ParseVersion(info.Version); err != nil {
		return fmt.Errorf("安装器版本格式无效：%q", info.Version)
	}
	download, err := httpsDownloadURL(info.Download)
	if err != nil {
		return fmt.Errorf("安装器下载地址无效：%w", err)
	}
	u, err := url.Parse(download)
	if err != nil || u.Host != "www.sucaijun.com" {
		return fmt.Errorf("安装器下载地址必须是官网 HTTPS 页面")
	}
	return nil
}

func httpsDownloadURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("地址为空")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if u.Scheme != "https" || u.Host == "" {
		return "", fmt.Errorf("必须是 https URL")
	}
	return u.String(), nil
}
