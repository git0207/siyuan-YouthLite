// SPDX-License-Identifier: AGPL-3.0-or-later

package backuprepo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"runtime"
	"sync"
	"syscall"
	"time"

	"github.com/siyuan-note/logging"
)

// Dejavu 在每批开始时就固定了工作协程数，因此在实际发出 PUT 前再控制本轮在途请求。
type uploadWindow struct {
	mu                       sync.Mutex
	limit, active, successes int
	changed                  chan struct{}
}

func (w *uploadWindow) acquire(ctx context.Context) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	for w.active >= w.limit {
		if w.changed == nil {
			w.changed = make(chan struct{})
		}
		changed := w.changed
		w.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-changed:
		}
		w.mu.Lock()
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	w.active++
	return nil
}

func (w *uploadWindow) release(maximum int, temporary, success bool) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.active--
	if temporary {
		w.limit = max(1, w.limit/2)
		w.successes = 0
	} else if success && w.limit < maximum {
		w.successes++
		if w.successes >= 16 {
			w.limit++
			w.successes = 0
		}
	}
	if w.changed != nil && w.active < w.limit {
		close(w.changed)
		w.changed = nil
	}
	return w.limit
}

func temporaryUploadError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var n net.Error
	return errors.Is(err, ErrTimeout) || errors.Is(err, context.DeadlineExceeded) ||
		(errors.As(err, &n) && n.Timeout()) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNABORTED) || errors.Is(err, syscall.EPIPE) ||
		// Windows 的 wsarecv 可能直接返回 WSAETIMEDOUT，外层 SDK 不一定实现 net.Error。
		(runtime.GOOS == "windows" && (errors.Is(err, syscall.Errno(10060)) ||
			errors.Is(err, syscall.Errno(10054)) || errors.Is(err, syscall.Errno(10053))))
}

// 仅重发内容寻址的不可覆盖对象。服务端已落盘但应答丢失时，沿用外层的已存在处理。
func (c *OSSSyncCloud) putChunk(ctx context.Context, key string, data []byte) error {
	const maxRetries = 2
	for attempt := 0; ; attempt++ {
		if err := c.uploads.acquire(ctx); err != nil {
			return err
		}
		// 包含 SDK 内部重试，避免一次请求耗尽整轮同步的三分钟预算。
		request, cancel := context.WithTimeout(ctx, 40*time.Second)
		err := c.store.Put(request, key, data, PutOptions{ForbidOverwrite: true})
		cancel()
		temporary := temporaryUploadError(err)
		limit := c.uploads.release(c.concurrent, temporary, err == nil || errors.Is(err, ErrAlreadyExists))
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !temporary {
			return err
		}
		if attempt == maxRetries {
			return fmt.Errorf("数据块上传已重试 %d 次，网络仍异常：%w", attempt, err)
		}
		// 在并发窗口外退避，允许其余数据块继续传输。
		delay := (500 * time.Millisecond) << attempt
		logging.LogWarnf("OSS chunk upload retry %d/%d, concurrency=%d", attempt+1, maxRetries, limit)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay + rand.N(delay/2)):
		}
	}
}
