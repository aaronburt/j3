package execclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"time"

	"github.com/coder/websocket"

	"github.com/aaronburt/j3/internal/ipc"
)

const (
	maxBodyBytes     = 8 << 20
	maxLineBytes     = 512 << 10
	maxStreamChunks  = 50000
	maxStreamBytes   = 8 << 20
	maxMatches       = 1000
	unaryTimeout     = 30 * time.Second
	streamGrace      = 15 * time.Second
	maxErrorBodySize = 4 << 10
	maxPTYFrameBytes = 1 << 20
)

var (
	ErrLimit     = errors.New("execd response exceeded limits")
	ptyIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,32}$`)
)

type Client struct {
	http *http.Client
}

func New(socket string) *Client {
	return &Client{http: &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", socket)
			},
			DisableKeepAlives: true,
		},
	}}
}

func (c *Client) post(ctx context.Context, path string, in any) (*http.Response, error) {
	body, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://execd"+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.http.Do(req)
}

func statusError(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodySize))
	var e ipc.ErrorResponse
	if json.Unmarshal(b, &e) == nil && e.Error != "" {
		return fmt.Errorf("execd: %s", e.Error)
	}
	return fmt.Errorf("execd: status %d", resp.StatusCode)
}

func decodeBounded(resp *http.Response, out any) error {
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil {
		return err
	}
	if len(b) > maxBodyBytes {
		return fmt.Errorf("%w: body over %d bytes", ErrLimit, maxBodyBytes)
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("execd: malformed response: %w", err)
	}
	return nil
}

func (c *Client) call(ctx context.Context, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, unaryTimeout)
	defer cancel()
	resp, err := c.post(ctx, path, in)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return statusError(resp)
	}
	return decodeBounded(resp, out)
}

func (c *Client) Health(ctx context.Context) (ipc.HealthResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, unaryTimeout)
	defer cancel()
	var h ipc.HealthResponse
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://execd/health", nil)
	if err != nil {
		return h, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return h, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return h, statusError(resp)
	}
	return h, decodeBounded(resp, &h)
}

func (c *Client) DialPTY(ctx context.Context, id string) (*websocket.Conn, error) {
	if !ptyIDPattern.MatchString(id) {
		return nil, errors.New("execd: invalid pty id")
	}
	conn, resp, err := websocket.Dial(ctx, "http://execd/pty/"+id, &websocket.DialOptions{HTTPClient: c.http})
	if err != nil {
		if resp != nil && resp.Body != nil {
			defer resp.Body.Close()
		}
		if resp != nil && resp.StatusCode != http.StatusSwitchingProtocols {
			return nil, statusError(resp)
		}
		return nil, err
	}
	conn.SetReadLimit(maxPTYFrameBytes)
	return conn, nil
}

func (c *Client) FileRead(ctx context.Context, req ipc.FileReadRequest) (ipc.FileReadResponse, error) {
	var out ipc.FileReadResponse
	err := c.call(ctx, "/fs/read", req, &out)
	return out, err
}

const maxBinaryReadBytes = 10 << 20

func (c *Client) FileReadBytes(ctx context.Context, req ipc.FileReadBytesRequest) ([]byte, error) {
	limit := req.MaxBytes
	if limit <= 0 || limit > maxBinaryReadBytes {
		limit = maxBinaryReadBytes
	}
	req.MaxBytes = limit
	ctx, cancel := context.WithTimeout(ctx, unaryTimeout)
	defer cancel()
	resp, err := c.post(ctx, "/fs/read-bytes", req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, statusError(resp)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(b) > limit {
		return nil, fmt.Errorf("%w: binary body over %d bytes", ErrLimit, limit)
	}
	return b, nil
}

func (c *Client) FileWrite(ctx context.Context, req ipc.FileWriteRequest) error {
	var out struct{}
	return c.call(ctx, "/fs/write", req, &out)
}

func (c *Client) FilePatch(ctx context.Context, req ipc.FilePatchRequest) error {
	var out struct{}
	return c.call(ctx, "/fs/patch", req, &out)
}

func (c *Client) FileSearch(ctx context.Context, req ipc.FileSearchRequest) (ipc.FileSearchResponse, error) {
	var out ipc.FileSearchResponse
	if err := c.call(ctx, "/fs/search", req, &out); err != nil {
		return out, err
	}
	if len(out.Matches) > maxMatches {
		return ipc.FileSearchResponse{}, fmt.Errorf("%w: %d matches", ErrLimit, len(out.Matches))
	}
	return out, nil
}

func validStream(s string) bool {
	switch s {
	case ipc.StreamStdout, ipc.StreamStderr, ipc.StreamExit, ipc.StreamError:
		return true
	}
	return false
}

func (c *Client) ExecStream(ctx context.Context, req ipc.ExecRequest, onChunk func(ipc.ExecChunk)) (ipc.ExecChunk, error) {
	timeout := req.TimeoutSec
	if timeout <= 0 {
		timeout = ipc.DefaultTimeoutSec
	}
	timeout = min(timeout, ipc.MaxTimeoutSec)
	return c.stream(ctx, "/exec", req, time.Duration(timeout)*time.Second, onChunk)
}

// aptTimeout is a little over what execd allows an install, which may also
// wait for one ahead of it.
const aptTimeout = 20 * time.Minute

// AptInstall has execd install packages as root. Callers must have the user's
// approval first.
func (c *Client) AptInstall(ctx context.Context, req ipc.AptInstallRequest, onChunk func(ipc.ExecChunk)) (ipc.ExecChunk, error) {
	return c.stream(ctx, "/apt/install", req, aptTimeout, onChunk)
}

func (c *Client) stream(ctx context.Context, path string, in any, timeout time.Duration, onChunk func(ipc.ExecChunk)) (ipc.ExecChunk, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout+streamGrace)
	defer cancel()

	resp, err := c.post(ctx, path, in)
	if err != nil {
		return ipc.ExecChunk{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ipc.ExecChunk{}, statusError(resp)
	}

	reader := bufio.NewReaderSize(resp.Body, 64<<10)
	chunks, total := 0, 0
	for {
		line, err := readLine(reader)
		if err == io.EOF {
			return ipc.ExecChunk{}, errors.New("execd: stream ended without a final chunk")
		}
		if err != nil {
			return ipc.ExecChunk{}, err
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		chunks++
		if chunks > maxStreamChunks {
			return ipc.ExecChunk{}, fmt.Errorf("%w: more than %d chunks", ErrLimit, maxStreamChunks)
		}
		var chunk ipc.ExecChunk
		if err := json.Unmarshal(line, &chunk); err != nil {
			return ipc.ExecChunk{}, fmt.Errorf("execd: malformed chunk: %w", err)
		}
		if !validStream(chunk.Stream) {
			return ipc.ExecChunk{}, fmt.Errorf("execd: unknown stream %q", chunk.Stream)
		}
		total += len(chunk.Data)
		if total > maxStreamBytes {
			return ipc.ExecChunk{}, fmt.Errorf("%w: stream over %d bytes", ErrLimit, maxStreamBytes)
		}
		if chunk.Stream == ipc.StreamExit || chunk.Stream == ipc.StreamError {
			return chunk, nil
		}
		onChunk(chunk)
	}
}

func readLine(r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		part, isPrefix, err := r.ReadLine()
		if err != nil {
			if err == io.EOF && len(line) > 0 {
				return line, nil
			}
			return nil, err
		}
		line = append(line, part...)
		if len(line) > maxLineBytes {
			return nil, fmt.Errorf("%w: line over %d bytes", ErrLimit, maxLineBytes)
		}
		if !isPrefix {
			return line, nil
		}
	}
}
