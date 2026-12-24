package agentapi

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStreamReportsAgentErrorWhenUploadRejectedEarly(t *testing.T) {
	dir, err := os.MkdirTemp("", "agt")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "a.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		ReadRequest(bufio.NewReader(conn))
		WriteJSONLine(conn, Response{OK: false, Error: "Kuota penyimpanan website penuh."})
		conn.Close()
	}()

	body := bytes.NewReader(make([]byte, 64<<20))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client := &Client{Socket: socket}
	err = client.Call(ctx, Request{Op: "files.put", BodySize: int64(body.Len())}, body, nil)
	var public *Error
	if !errors.As(err, &public) || public.Message != "Kuota penyimpanan website penuh." {
		t.Fatalf("Call error = %v, want agent quota message", err)
	}
}
