package steam

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const DebugAddress = "127.0.0.1:8080"
const DebugPort = 8080
const ProbeTimeout = 5 * time.Second

var ErrCEFStarting = errors.New("Steam CEF 尚未就绪")

var cefHTTP = &http.Client{
	Timeout: ProbeTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

var cefWebSocketHTTP = &http.Client{
	Transport:     &http.Transport{DialContext: (&net.Dialer{Timeout: 10 * time.Second}).DialContext},
	CheckRedirect: cefHTTP.CheckRedirect,
}

type Target struct {
	ID                   string `json:"id"`
	Title                string `json:"title"`
	Type                 string `json:"type"`
	URL                  string `json:"url"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

type ExtensionState struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Enabled bool   `json:"enabled"`
	State   string `json:"state,omitempty"`
	Found   bool   `json:"found"`
	Error   string `json:"error,omitempty"`
}

const mainWindowUserAgent = "useragent=Valve%20Steam%20Client"

// FindMainWindow 识别 Steam 主窗口。
// 注: 现场 json/list 中该窗口 title 为 Steam，URL 含 useragent=Valve%20Steam%20Client；主窗口和 SharedJSContext 都没有 chrome.management
func FindMainWindow(targets []Target) (Target, bool) {
	for _, target := range targets {
		if target.Type == "page" && target.Title == "Steam" && strings.Contains(target.URL, mainWindowUserAgent) && target.WebSocketDebuggerURL != "" {
			return target, true
		}
	}
	return Target{}, false
}

func FindExtensionsPage(targets []Target) (Target, bool) {
	for _, target := range targets {
		if target.Type != "page" || target.ID == "" || target.WebSocketDebuggerURL == "" {
			continue
		}
		if strings.HasPrefix(target.URL, "chrome://extensions/") {
			return target, true
		}
	}
	return Target{}, false
}

func HasDebuggableTarget(targets []Target) bool {
	for _, target := range targets {
		if target.ID != "" && target.WebSocketDebuggerURL != "" {
			return true
		}
	}
	return false
}

func CEFStarting(err error) bool {
	var netErr net.Error
	return errors.Is(err, ErrCEFStarting) ||
		errors.Is(err, syscall.ECONNREFUSED) ||
		errors.As(err, &netErr) && netErr.Timeout()
}

func ListTargets(ctx context.Context) ([]Target, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+DebugAddress+"/json/list", nil)
	if err != nil {
		return nil, err
	}
	resp, err := cefHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("连接 Steam CEF 失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusServiceUnavailable {
		return nil, fmt.Errorf("%w：Steam CEF 返回 HTTP %d", ErrCEFStarting, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Steam CEF 返回 HTTP %d", resp.StatusCode)
	}
	var targets []Target
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&targets); err != nil {
		return nil, fmt.Errorf("Steam CEF 目标列表无效：%w", err)
	}
	return targets, nil
}

func WaitReady(ctx context.Context, timeout time.Duration) error {
	return WaitTargets(ctx, timeout, ListTargets)
}

// WaitTargets 限制整个等待，包括在途 HTTP 请求；空列表属于启动中
func WaitTargets(ctx context.Context, timeout time.Duration, list func(context.Context) ([]Target, error)) error {
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var last error
	for {
		if waitCtx.Err() == nil {
			targets, err := list(waitCtx)
			if waitCtx.Err() == nil {
				switch {
				case err == nil && HasDebuggableTarget(targets):
					return nil
				case err == nil:
					last = fmt.Errorf("%w：尚无可调试目标", ErrCEFStarting)
				case CEFStarting(err):
					last = err
				default:
					return err
				}
			} else if last == nil {
				last = err
			}
		}
		select {
		case <-waitCtx.Done():
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if last != nil {
				return fmt.Errorf("等待 Steam CEF 超时（http://%s/json/list）：%w", DebugAddress, errors.Join(last, waitCtx.Err()))
			}
			return fmt.Errorf("等待 Steam CEF 超时（http://%s/json/list）：%w", DebugAddress, waitCtx.Err())
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func OpenExtensionsPage(ctx context.Context) (Target, error) {
	endpoint := "http://" + DebugAddress + "/json/new?" + url.QueryEscape("chrome://extensions/")
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint, nil)
	if err != nil {
		return Target{}, err
	}
	client := *cefHTTP
	client.Timeout = 10 * time.Second
	resp, err := client.Do(req)
	if err != nil {
		return Target{}, fmt.Errorf("打开 Steam 扩展管理页失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return Target{}, fmt.Errorf("打开 Steam 扩展管理页失败：HTTP %d", resp.StatusCode)
	}
	var target Target
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&target); err != nil {
		return Target{}, fmt.Errorf("Steam CEF 新目标响应无效：%w", err)
	}
	if target.ID == "" || target.WebSocketDebuggerURL == "" {
		return Target{}, fmt.Errorf("Steam CEF 新目标缺少调试地址")
	}
	return target, nil
}

func ReadExtensionState(ctx context.Context, target Target, extensionID string) (ExtensionState, error) {
	if extensionID == "" {
		return ExtensionState{}, fmt.Errorf("Steam CEF 目标或扩展 ID 为空")
	}
	expression := fmt.Sprintf(`(async()=>{try{const e=await chrome.management.get(%q);return {found:true,id:e.id,version:e.version,enabled:e.enabled,state:e.state||""};}catch(err){return {found:false,error:String(err&&err.message?err.message:err)};}})()`, extensionID)
	var state ExtensionState
	if err := evaluateTarget(ctx, target, expression, &state); err != nil {
		return ExtensionState{}, fmt.Errorf("读取 Steam CEF 扩展状态失败：%w", err)
	}
	if state.Found {
		if state.ID == "" {
			return ExtensionState{}, fmt.Errorf("Steam CEF 未返回扩展状态")
		}
		return state, nil
	}
	if isMissingExtensionError(state.Error, extensionID) {
		return ExtensionState{Found: false, Error: state.Error}, nil
	}
	if state.Error == "" {
		return ExtensionState{}, fmt.Errorf("Steam CEF 未返回扩展状态")
	}
	return ExtensionState{}, fmt.Errorf("读取 Steam CEF 扩展状态失败：%s", state.Error)
}

// ReadDeveloperMode 只做诊断，当前页面没有读取能力时返回 nil
func ReadDeveloperMode(ctx context.Context, target Target) (*bool, error) {
	const expression = `(async()=>{
		if(typeof chrome==="undefined"||typeof chrome.developerPrivate?.getProfileConfiguration!=="function") return {available:false};
		const profile=await chrome.developerPrivate.getProfileConfiguration();
		return {available:true,inDeveloperMode:profile.inDeveloperMode};
	})()`
	var out struct {
		Available       *bool `json:"available"`
		InDeveloperMode *bool `json:"inDeveloperMode"`
	}
	if err := evaluateTarget(ctx, target, expression, &out); err != nil {
		return nil, fmt.Errorf("读取 Steam 开发者模式失败：%w", err)
	}
	if out.Available == nil || *out.Available && out.InDeveloperMode == nil {
		return nil, fmt.Errorf("Steam CEF 未返回有效的开发者模式结果")
	}
	if !*out.Available {
		return nil, nil
	}
	return out.InDeveloperMode, nil
}

func WaitExtensionsAPI(ctx context.Context, target Target, timeout time.Duration, onConnected func()) error {
	const expression = `({ready:typeof chrome!=="undefined"&&!!chrome.management&&typeof chrome.management.get==="function"})`
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := dialTarget(waitCtx, target)
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	if onConnected != nil {
		onConnected()
	}
	// 管理页初始化期间复用已连接的目标，不在短轮询中反复重拨 WebSocket
	for requestID := 1; ; requestID++ {
		var out struct {
			Ready bool `json:"ready"`
		}
		err := evaluate(waitCtx, conn, requestID, expression, &out)
		if err == nil && out.Ready {
			return nil
		}
		if err != nil && waitCtx.Err() == nil {
			return err
		}
		select {
		case <-waitCtx.Done():
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("等待 Steam 扩展管理页 API 超时：%w", errors.Join(waitCtx.Err(), err))
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func isMissingExtensionError(message, extensionID string) bool {
	return strings.Contains(message, "Failed to find extension with id") && strings.Contains(message, extensionID)
}

func evaluateTarget(ctx context.Context, target Target, expression string, dest any) error {
	conn, err := dialTarget(ctx, target)
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	return evaluate(ctx, conn, 1, expression, dest)
}

func dialTarget(ctx context.Context, target Target) (*websocket.Conn, error) {
	u, err := url.Parse(target.WebSocketDebuggerURL)
	if err != nil {
		return nil, fmt.Errorf("Steam CEF WebSocket 地址无效：%w", err)
	}
	if u.Scheme != "ws" || !net.ParseIP(u.Hostname()).IsLoopback() {
		return nil, fmt.Errorf("Steam CEF WebSocket 需要本机回环地址")
	}
	conn, _, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{HTTPClient: cefWebSocketHTTP})
	if err != nil {
		return nil, fmt.Errorf("连接 Steam CEF WebSocket 失败：%w", errors.Join(err, ctx.Err()))
	}
	conn.SetReadLimit(4 << 20)
	return conn, nil
}

func evaluate(ctx context.Context, conn *websocket.Conn, id int, expression string, dest any) error {
	request := map[string]any{"id": id, "method": "Runtime.evaluate", "params": map[string]any{"expression": expression, "awaitPromise": true, "returnByValue": true}}
	if err := wsjson.Write(ctx, conn, request); err != nil {
		return fmt.Errorf("发送 Steam CEF 请求失败：%w", errors.Join(err, ctx.Err()))
	}
	for {
		var response struct {
			ID     *int   `json:"id"`
			Method string `json:"method"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
			Result struct {
				Result struct {
					Value json.RawMessage `json:"value"`
				} `json:"result"`
				ExceptionDetails *struct {
					Text      string `json:"text"`
					Exception struct {
						Description string `json:"description"`
					} `json:"exception"`
				} `json:"exceptionDetails"`
			} `json:"result"`
		}
		kind, frame, err := conn.Read(ctx)
		if err != nil {
			return fmt.Errorf("读取 Steam CEF 响应失败：%w", errors.Join(err, ctx.Err()))
		}
		if kind != websocket.MessageText {
			return fmt.Errorf("Steam CEF 返回了非文本消息")
		}
		if err := json.Unmarshal(frame, &response); err != nil {
			return fmt.Errorf("Steam CEF 响应不是有效 JSON 对象：%w", err)
		}
		if response.ID == nil && response.Method != "" {
			continue // CDP 事件没有请求 ID
		}
		if response.ID == nil || *response.ID != id {
			return fmt.Errorf("Steam CEF 响应的请求 ID 无效")
		}
		if response.Error != nil {
			return fmt.Errorf("Steam CEF 请求失败（%d）：%s", response.Error.Code, response.Error.Message)
		}
		if details := response.Result.ExceptionDetails; details != nil {
			detail := details.Exception.Description
			if detail == "" {
				detail = details.Text
			}
			if detail == "" {
				detail = "Steam CEF 执行失败"
			}
			return fmt.Errorf("%s", detail)
		}
		if dest == nil {
			return nil
		}
		if value := response.Result.Result.Value; len(value) == 0 || string(value) == "null" {
			return fmt.Errorf("Steam CEF 未返回结果")
		}
		if err := json.Unmarshal(response.Result.Result.Value, dest); err != nil {
			return fmt.Errorf("Steam CEF 返回值无效：%w", err)
		}
		return nil
	}
}
