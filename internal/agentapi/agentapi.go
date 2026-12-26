// Package agentapi defines the line-delimited protocol between the panel and
// the privileged NusaPanel agent.
package agentapi

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

const (
	MaxHeaderBytes = 64 << 10
	MaxUploadBytes = 256 << 20
)

type Request struct {
	Op              string   `json:"op"`
	Actor           string   `json:"actor"`
	Site            string   `json:"site,omitempty"`
	Domain          string   `json:"domain,omitempty"`
	Aliases         []string `json:"aliases,omitempty"`
	PHP             bool     `json:"php,omitempty"`
	Path            string   `json:"path,omitempty"`
	NewPath         string   `json:"new_path,omitempty"`
	PublicKey       string   `json:"public_key,omitempty"`
	Snapshot        string   `json:"snapshot,omitempty"`
	RestoreFiles    bool     `json:"restore_files,omitempty"`
	RestoreDatabase bool     `json:"restore_database,omitempty"`
	DryRun          bool     `json:"dry_run,omitempty"`
	HTTPSRedirect   bool     `json:"https_redirect,omitempty"`
	BodySize        int64    `json:"body_size,omitempty"`
	// Action and Payload carry operation-specific input for site features.
	Action  string          `json:"action,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

type Response struct {
	OK       bool            `json:"ok"`
	Error    string          `json:"error,omitempty"`
	Data     json.RawMessage `json:"data,omitempty"`
	BodySize int64           `json:"body_size,omitempty"`
}

type FileEntry struct {
	Name     string    `json:"name"`
	Type     string    `json:"type"`
	Size     int64     `json:"size"`
	Mode     string    `json:"mode"`
	Modified time.Time `json:"modified"`
}

type Snapshot struct {
	ID   string    `json:"id"`
	Time time.Time `json:"time"`
}

// Error is a message that is safe to show to panel users.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

type Client struct {
	Socket string
}

func ReadRequest(reader *bufio.Reader) (Request, error) {
	line, err := readLine(reader)
	if err != nil {
		return Request{}, err
	}
	var request Request
	if err := json.Unmarshal(line, &request); err != nil {
		return Request{}, fmt.Errorf("decode request: %w", err)
	}
	if request.BodySize < 0 || request.BodySize > MaxUploadBytes {
		return Request{}, errors.New("invalid body size")
	}
	return request, nil
}

func ReadResponse(reader *bufio.Reader) (Response, error) {
	line, err := readLine(reader)
	if err != nil {
		return Response{}, err
	}
	var response Response
	if err := json.Unmarshal(line, &response); err != nil {
		return Response{}, fmt.Errorf("decode response: %w", err)
	}
	if response.BodySize < 0 {
		return Response{}, errors.New("invalid body size")
	}
	return response, nil
}

func readLine(reader *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, isPrefix, err := reader.ReadLine()
		if err != nil {
			return nil, err
		}
		line = append(line, chunk...)
		if len(line) > MaxHeaderBytes {
			return nil, errors.New("header too large")
		}
		if !isPrefix {
			return line, nil
		}
	}
}

func WriteJSONLine(w io.Writer, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = w.Write(append(data, '\n'))
	return err
}

// Call sends a request with an optional body and decodes the response data
// into out. Use Stream for responses that carry a body.
func (c *Client) Call(ctx context.Context, request Request, body io.Reader, out any) error {
	response, stream, err := c.Stream(ctx, request, body)
	if err != nil {
		return err
	}
	stream.Close()
	if out != nil && len(response.Data) > 0 {
		if err := json.Unmarshal(response.Data, out); err != nil {
			return fmt.Errorf("decode agent data: %w", err)
		}
	}
	return nil
}

type bodyStream struct {
	io.Reader
	conn net.Conn
}

func (b bodyStream) Close() error { return b.conn.Close() }

// Stream returns the response header and its body; the caller must close the body.
func (c *Client) Stream(ctx context.Context, request Request, body io.Reader) (Response, io.ReadCloser, error) {
	if c == nil || c.Socket == "" {
		return Response{}, nil, &Error{Message: "Agent OnaxPanel belum dikonfigurasi."}
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", c.Socket)
	if err != nil {
		return Response{}, nil, fmt.Errorf("connect agent: %w", err)
	}
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Now()) })
	fail := func(err error) (Response, io.ReadCloser, error) {
		stop()
		conn.Close()
		return Response{}, nil, err
	}
	writer := bufio.NewWriter(conn)
	if err := WriteJSONLine(writer, request); err != nil {
		return fail(err)
	}
	if request.BodySize > 0 {
		if body == nil {
			return fail(errors.New("missing request body"))
		}
		written, err := io.Copy(writer, io.LimitReader(body, request.BodySize))
		if err != nil {
			// The agent may reject an upload early (for example when the quota is
			// full) and close the connection; surface its message when available.
			conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			if response, readErr := ReadResponse(bufio.NewReader(conn)); readErr == nil && !response.OK && response.Error != "" {
				return fail(&Error{Message: response.Error})
			}
			return fail(fmt.Errorf("send body: %w", err))
		}
		if written != request.BodySize {
			return fail(&Error{Message: "Unggahan terputus."})
		}
	}
	if err := writer.Flush(); err != nil {
		return fail(err)
	}
	reader := bufio.NewReader(conn)
	response, err := ReadResponse(reader)
	if err != nil {
		return fail(fmt.Errorf("read agent response: %w", err))
	}
	if !response.OK {
		message := response.Error
		if message == "" {
			message = "Agent menolak permintaan."
		}
		return fail(&Error{Message: message})
	}
	stop()
	return response, bodyStream{Reader: io.LimitReader(reader, response.BodySize), conn: conn}, nil
}
