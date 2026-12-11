package release

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"time"

	"steam-buff-extension-installer/internal/model"
)

const (
	ManifestTimeout  = 30 * time.Second
	DownloadTimeout  = 5 * time.Minute
	DownloadAttempts = 3
)

// NewHTTPClient 使用默认传输（允许 HTTP/2）；超时由各请求自己的 context 控制
func NewHTTPClient() *http.Client {
	return &http.Client{Transport: cloneDefaultTransport()}
}

func cloneDefaultTransport() *http.Transport {
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		return base.Clone()
	}
	return &http.Transport{}
}

func withTimeout(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, timeout)
}

// RetryableDownload 判断是否属于可重试的下载中断
func RetryableDownload(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNABORTED) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	// net/http 的 HTTP/2 stream error 类型未导出，仅保留已见到的 peer INTERNAL_ERROR
	msg := err.Error()
	return strings.Contains(msg, "stream error: stream ID ") && strings.HasSuffix(msg, "; INTERNAL_ERROR; received from peer")
}

// FriendlyDownloadError 把瞬时网络失败转成界面可读说明
func FriendlyDownloadError(target model.Target, err error) error {
	if err == nil {
		return nil
	}
	if RetryableDownload(err) {
		return fmt.Errorf("下载 %s 包失败，网络中断或超时：%w", target, err)
	}
	return err
}

// DownloadWithRetry 对瞬时失败用同一默认客户端重试；每次回调必须自己清空并重写目标文件
func DownloadWithRetry(ctx context.Context, attempts int, download func() error) error {
	if attempts < 1 {
		attempts = 1
	}
	var err error
	for i := 0; i < attempts; i++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err = download()
		if err == nil {
			return nil
		}
		if i == attempts-1 || !RetryableDownload(err) {
			return err
		}
	}
	return err
}
