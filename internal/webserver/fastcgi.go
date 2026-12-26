package webserver

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/textproto"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	fcgiVersion1      = 1
	fcgiBeginRequest  = 1
	fcgiEndRequest    = 3
	fcgiParams        = 4
	fcgiStdin         = 5
	fcgiStdout        = 6
	fcgiStderr        = 7
	fcgiResponderRole = 1
	fcgiRequestID     = 1
	fcgiMaxRecordSize = 65535
	fcgiMaxHeaderSize = 64 << 10
)

var (
	errRequestBodyTooLarge = errors.New("request body exceeds configured limit")
	errPHPFpmNotConfigured = errors.New("PHP-FPM is not configured for this site")
)

func servePHP(w http.ResponseWriter, r *http.Request, site Site, scriptPath, scriptName string, maxBody int64, logger *log.Logger) (bool, error) {
	if r.ContentLength > maxBody {
		return false, errRequestBodyTooLarge
	}
	if site.PHPFpmSocket == "" {
		return false, errPHPFpmNotConfigured
	}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(r.Context(), "unix", site.PHPFpmSocket)
	if err != nil {
		return false, fmt.Errorf("connect to PHP-FPM socket: %w", err)
	}
	defer conn.Close()
	if site.PHPFpmPeerUID != nil {
		if err := verifyPeerUID(conn, *site.PHPFpmPeerUID); err != nil {
			return false, fmt.Errorf("verify PHP-FPM socket peer: %w", err)
		}
	}
	stopClose := context.AfterFunc(r.Context(), func() { _ = conn.Close() })
	defer stopClose()
	if err := conn.SetDeadline(time.Now().Add(65 * time.Second)); err != nil {
		return false, fmt.Errorf("set PHP-FPM deadline: %w", err)
	}

	if err := writeFCGIRecord(conn, fcgiBeginRequest, fcgiRequestID, []byte{
		0, fcgiResponderRole, 0, 0, 0, 0, 0, 0,
	}); err != nil {
		return false, fmt.Errorf("write FastCGI begin request: %w", err)
	}
	documentRoot := site.Root
	if site.PHPFpmRoot != "" {
		documentRoot = site.PHPFpmRoot
	}
	params := makeCGIParams(r, documentRoot, scriptPath, scriptName)
	encodedParams := encodeFCGIParams(params)
	if err := writeFCGIRecords(conn, fcgiParams, fcgiRequestID, encodedParams); err != nil {
		return false, fmt.Errorf("write FastCGI params: %w", err)
	}
	if err := writeFCGIRecord(conn, fcgiParams, fcgiRequestID, nil); err != nil {
		return false, fmt.Errorf("finish FastCGI params: %w", err)
	}

	body := r.Body
	if body == nil {
		body = http.NoBody
	}
	if _, err := writeFCGIStream(conn, fcgiStdin, fcgiRequestID, body, maxBody); err != nil {
		return false, err
	}
	if err := writeFCGIRecord(conn, fcgiStdin, fcgiRequestID, nil); err != nil {
		return false, fmt.Errorf("finish FastCGI stdin: %w", err)
	}

	return readFCGIResponse(conn, w, logger)
}

func makeCGIParams(r *http.Request, root, scriptPath, scriptName string) map[string]string {
	serverName := normalizeHost(r.Host)
	serverPort := "80"
	scheme := "http"
	if r.TLS != nil {
		serverPort = "443"
		scheme = "https"
	}
	if _, port, err := net.SplitHostPort(r.Host); err == nil && port != "" {
		serverPort = port
	}

	serverAddr := "127.0.0.1"
	if localAddr, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		if host, _, err := net.SplitHostPort(localAddr.String()); err == nil {
			serverAddr = host
		}
	}
	remoteAddr := clientIP(r.RemoteAddr)
	remotePort := ""
	if _, port, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		remotePort = port
	}

	params := map[string]string{
		"GATEWAY_INTERFACE": "CGI/1.1",
		"SERVER_SOFTWARE":   "OnaxPanel-Web",
		"SERVER_PROTOCOL":   r.Proto,
		"REQUEST_METHOD":    r.Method,
		"REQUEST_URI":       r.URL.RequestURI(),
		"QUERY_STRING":      r.URL.RawQuery,
		"DOCUMENT_ROOT":     root,
		"SCRIPT_FILENAME":   scriptPath,
		"SCRIPT_NAME":       scriptName,
		"SERVER_NAME":       serverName,
		"SERVER_ADDR":       serverAddr,
		"SERVER_PORT":       serverPort,
		"REQUEST_SCHEME":    scheme,
		"REMOTE_ADDR":       remoteAddr,
		"REMOTE_PORT":       remotePort,
		"REDIRECT_STATUS":   "200",
	}
	if r.TLS != nil {
		params["HTTPS"] = "on"
	}
	if contentType := r.Header.Get("Content-Type"); contentType != "" {
		params["CONTENT_TYPE"] = contentType
	}
	if r.ContentLength >= 0 {
		params["CONTENT_LENGTH"] = strconv.FormatInt(r.ContentLength, 10)
	}
	for header, values := range r.Header {
		canonical := http.CanonicalHeaderKey(header)
		if canonical == "Content-Type" || canonical == "Content-Length" {
			continue
		}
		name := "HTTP_" + strings.ToUpper(strings.ReplaceAll(canonical, "-", "_"))
		separator := ", "
		if canonical == "Cookie" {
			separator = "; "
		}
		params[name] = strings.Join(values, separator)
	}
	return params
}

func encodeFCGIParams(params map[string]string) []byte {
	keys := make([]string, 0, len(params))
	for key := range params {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	var encoded []byte
	for _, key := range keys {
		value := params[key]
		encoded = appendFCGILength(encoded, uint32(len(key)))
		encoded = appendFCGILength(encoded, uint32(len(value)))
		encoded = append(encoded, key...)
		encoded = append(encoded, value...)
	}
	return encoded
}

func appendFCGILength(dst []byte, length uint32) []byte {
	if length < 128 {
		return append(dst, byte(length))
	}
	return append(dst,
		byte(length>>24)|0x80,
		byte(length>>16),
		byte(length>>8),
		byte(length),
	)
}

func writeFCGIRecords(w io.Writer, recordType byte, requestID uint16, content []byte) error {
	for len(content) > 0 {
		size := len(content)
		if size > fcgiMaxRecordSize {
			size = fcgiMaxRecordSize
		}
		if err := writeFCGIRecord(w, recordType, requestID, content[:size]); err != nil {
			return err
		}
		content = content[size:]
	}
	return nil
}

func writeFCGIStream(w io.Writer, recordType byte, requestID uint16, reader io.Reader, limit int64) (int64, error) {
	buffer := make([]byte, 32<<10)
	var total int64
	for {
		n, readErr := reader.Read(buffer)
		if n > 0 {
			total += int64(n)
			if total > limit {
				return total, errRequestBodyTooLarge
			}
			if err := writeFCGIRecords(w, recordType, requestID, buffer[:n]); err != nil {
				return total, fmt.Errorf("write FastCGI stream: %w", err)
			}
		}
		if readErr == io.EOF {
			return total, nil
		}
		if readErr != nil {
			return total, fmt.Errorf("read request body: %w", readErr)
		}
	}
}

func writeFCGIRecord(w io.Writer, recordType byte, requestID uint16, content []byte) error {
	if len(content) > fcgiMaxRecordSize {
		return fmt.Errorf("FastCGI record is too large: %d", len(content))
	}
	header := []byte{
		fcgiVersion1,
		recordType,
		byte(requestID >> 8),
		byte(requestID),
		byte(len(content) >> 8),
		byte(len(content)),
		0,
		0,
	}
	if err := writeAll(w, header); err != nil {
		return err
	}
	return writeAll(w, content)
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

type fcgiRecord struct {
	recordType byte
	content    []byte
}

func readFCGIRecord(r io.Reader) (fcgiRecord, error) {
	var header [8]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return fcgiRecord{}, err
	}
	if header[0] != fcgiVersion1 {
		return fcgiRecord{}, fmt.Errorf("unsupported FastCGI version %d", header[0])
	}
	requestID := uint16(header[2])<<8 | uint16(header[3])
	if requestID != fcgiRequestID {
		return fcgiRecord{}, fmt.Errorf("unexpected FastCGI request id %d", requestID)
	}
	contentLength := int(header[4])<<8 | int(header[5])
	paddingLength := int(header[6])
	content := make([]byte, contentLength)
	if _, err := io.ReadFull(r, content); err != nil {
		return fcgiRecord{}, err
	}
	if paddingLength > 0 {
		padding := make([]byte, paddingLength)
		if _, err := io.ReadFull(r, padding); err != nil {
			return fcgiRecord{}, err
		}
	}
	return fcgiRecord{recordType: header[1], content: content}, nil
}

func readFCGIResponse(conn net.Conn, w http.ResponseWriter, logger *log.Logger) (bool, error) {
	var responseHeaders []byte
	committed := false
	for {
		record, err := readFCGIRecord(conn)
		if err != nil {
			return committed, fmt.Errorf("read FastCGI response: %w", err)
		}

		switch record.recordType {
		case fcgiStdout:
			if len(record.content) == 0 {
				continue
			}
			if !committed {
				responseHeaders = append(responseHeaders, record.content...)
				headerEnd, delimiterSize := findHeaderEnd(responseHeaders)
				if headerEnd < 0 {
					if len(responseHeaders) > fcgiMaxHeaderSize {
						return false, fmt.Errorf("PHP-FPM response headers exceed %d bytes", fcgiMaxHeaderSize)
					}
					continue
				}
				if headerEnd > fcgiMaxHeaderSize {
					return false, fmt.Errorf("PHP-FPM response headers exceed %d bytes", fcgiMaxHeaderSize)
				}
				statusCode, err := copyCGIHeaders(w.Header(), responseHeaders[:headerEnd])
				if err != nil {
					return false, err
				}
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.WriteHeader(statusCode)
				committed = true
				body := responseHeaders[headerEnd+delimiterSize:]
				if len(body) > 0 {
					if _, err := w.Write(body); err != nil {
						return true, fmt.Errorf("write PHP-FPM response: %w", err)
					}
				}
				responseHeaders = nil
				continue
			}
			if _, err := w.Write(record.content); err != nil {
				return true, fmt.Errorf("write PHP-FPM response: %w", err)
			}
		case fcgiStderr:
			if len(record.content) > 0 {
				logger.Printf("PHP-FPM stderr: %s", strings.TrimSpace(string(record.content)))
			}
		case fcgiEndRequest:
			if len(record.content) < 8 {
				return committed, fmt.Errorf("invalid FastCGI end request record")
			}
			if !committed {
				if len(responseHeaders) > 0 {
					return false, fmt.Errorf("PHP-FPM ended before completing response headers")
				}
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.WriteHeader(http.StatusOK)
				committed = true
			}
			if record.content[4] != 0 {
				return committed, fmt.Errorf("PHP-FPM returned protocol status %d", record.content[4])
			}
			return committed, nil
		}
	}
}

func findHeaderEnd(data []byte) (int, int) {
	if index := bytes.Index(data, []byte("\r\n\r\n")); index >= 0 {
		return index, 4
	}
	if index := bytes.Index(data, []byte("\n\n")); index >= 0 {
		return index, 2
	}
	return -1, 0
}

func copyCGIHeaders(destination http.Header, rawHeaders []byte) (int, error) {
	completeHeaders := append(append([]byte(nil), rawHeaders...), '\r', '\n', '\r', '\n')
	reader := textproto.NewReader(bufio.NewReader(bytes.NewReader(completeHeaders)))
	headers, err := reader.ReadMIMEHeader()
	if err != nil {
		return 0, fmt.Errorf("parse PHP-FPM response headers: %w", err)
	}
	statusCode := http.StatusOK
	for name, values := range headers {
		if strings.EqualFold(name, "Status") {
			if len(values) == 0 {
				return 0, fmt.Errorf("empty PHP-FPM Status header")
			}
			fields := strings.Fields(values[0])
			if len(fields) == 0 {
				return 0, fmt.Errorf("invalid PHP-FPM Status header")
			}
			code, err := strconv.Atoi(fields[0])
			if err != nil || code < 100 || code > 599 {
				return 0, fmt.Errorf("invalid PHP-FPM status code %q", fields[0])
			}
			statusCode = code
			continue
		}
		if isHopByHopHeader(name) || !validHeaderName(name) {
			continue
		}
		for _, value := range values {
			if strings.ContainsAny(value, "\r\n") {
				return 0, fmt.Errorf("invalid PHP-FPM header value for %q", name)
			}
			destination.Add(name, value)
		}
	}
	return statusCode, nil
}

func validHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for _, character := range name {
		if character <= 32 || character >= 127 || strings.ContainsRune("()<>@,;:\\\"/[]?={} \t", character) {
			return false
		}
	}
	return true
}

func isHopByHopHeader(name string) bool {
	switch strings.ToLower(name) {
	case "connection", "keep-alive", "proxy-authenticate", "proxy-authorization",
		"te", "trailer", "transfer-encoding", "upgrade":
		return true
	default:
		return false
	}
}
