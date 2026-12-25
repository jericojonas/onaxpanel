//go:build linux

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"nusapanel/internal/agentapi"
	"nusapanel/internal/managed"
)

type agent struct {
	registryPath string
	webConfig    string
	acmeWebroot  string
	peerUID      uint32
	peerGID      int
	mu           sync.Mutex // serializes provisioning changes
	logger       *log.Logger
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "worker" {
		os.Exit(runWorker(os.Args[2:]))
	}
	socket := flag.String("socket", managed.DefaultAgentSocket, "unix socket path")
	registry := flag.String("registry", managed.DefaultRegistry, "managed site registry")
	webConfig := flag.String("web-config", "/etc/nusapanel/web.json", "web server configuration")
	acme := flag.String("acme-webroot", managed.DefaultACMEWebroot, "shared ACME webroot")
	peer := flag.String("peer-user", "nusaweb", "only user allowed to connect")
	flag.Parse()

	logger := log.New(os.Stdout, "nusapanel-agent ", log.LstdFlags|log.LUTC)
	if os.Geteuid() != 0 {
		logger.Fatal("agent must run as root")
	}
	peerUser, err := user.Lookup(*peer)
	if err != nil {
		logger.Fatalf("lookup peer user: %v", err)
	}
	uid, _ := strconv.ParseUint(peerUser.Uid, 10, 32)
	gid, _ := strconv.Atoi(peerUser.Gid)
	a := &agent{registryPath: *registry, webConfig: *webConfig, acmeWebroot: *acme, peerUID: uint32(uid), peerGID: gid, logger: logger}

	if err := os.MkdirAll(filepath.Dir(*socket), 0750); err != nil {
		logger.Fatalf("create socket directory: %v", err)
	}
	if err := os.Chown(filepath.Dir(*socket), 0, gid); err != nil {
		logger.Fatalf("own socket directory: %v", err)
	}
	if err := os.Chmod(filepath.Dir(*socket), 0750); err != nil {
		logger.Fatalf("secure socket directory: %v", err)
	}
	_ = os.Remove(*socket)
	listener, err := net.Listen("unix", *socket)
	if err != nil {
		logger.Fatalf("listen: %v", err)
	}
	if err := os.Chown(*socket, 0, gid); err != nil {
		logger.Fatalf("own socket: %v", err)
	}
	if err := os.Chmod(*socket, 0660); err != nil {
		logger.Fatalf("secure socket: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		listener.Close()
	}()
	go a.repairLoop(ctx)
	go a.scheduleLoop(ctx)
	logger.Printf("listening on %s for uid %d", *socket, uid)
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			logger.Printf("accept: %v", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go a.handle(conn.(*net.UnixConn))
	}
}

// repairLoop periodically restores web-server read access for files uploaded
// over SFTP with overly strict permissions.
func (a *agent) repairLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		registry, err := a.loadRegistry()
		if err != nil {
			continue
		}
		for _, site := range registry.Sites {
			if ctx.Err() != nil {
				return
			}
			data, _, err := a.runWorker(site, workerRequest{Request: agentapi.Request{Op: "files.repair", Actor: "system"}, Account: site.Name}, nil)
			if err != nil {
				a.logger.Printf("op=files.repair site=%q outcome=%q", site.Name, err.Error())
				continue
			}
			if raw, ok := data.(json.RawMessage); ok && !strings.Contains(string(raw), `"fixed":0`) {
				a.logger.Printf("op=files.repair site=%q result=%s", site.Name, raw)
			}
		}
	}
}

func (a *agent) handle(conn *net.UnixConn) {
	defer conn.Close()
	raw, err := conn.SyscallConn()
	if err != nil {
		return
	}
	var cred *unix.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil || credErr != nil || cred.Uid != a.peerUID {
		a.logger.Printf("rejected connection from unexpected peer")
		return
	}
	conn.SetDeadline(time.Now().Add(30 * time.Minute))
	reader := bufio.NewReaderSize(conn, 64<<10)
	request, err := agentapi.ReadRequest(reader)
	if err != nil {
		a.logger.Printf("read request: %v", err)
		return
	}
	var body io.Reader = io.LimitReader(reader, request.BodySize)
	writer := bufio.NewWriterSize(conn, 64<<10)
	defer writer.Flush()
	started := time.Now()
	data, stream, err := a.dispatch(request, body)
	if stream != nil {
		defer stream.Close()
	}
	outcome := "ok"
	if err != nil {
		outcome = "error: " + err.Error()
	}
	switch request.Op {
	case "files.list", "site.status", "restore.snapshots", "site.logs", "backup.list", "server.processes", "server.services", "php.versions",
		"server.health", "server.journal", "site.phpinfo":
	default:
		a.logger.Printf("op=%s actor=%q site=%q path=%q outcome=%q duration=%s", request.Op, request.Actor, request.Site, request.Path, outcome, time.Since(started).Round(time.Millisecond))
	}
	if err != nil {
		var public *agentapi.Error
		message := "Operasi gagal di VPS. Periksa journal nusapanel-agent."
		if errors.As(err, &public) {
			message = public.Message
		}
		agentapi.WriteJSONLine(writer, agentapi.Response{OK: false, Error: message})
		return
	}
	response := agentapi.Response{OK: true}
	if data != nil {
		encoded, err := json.Marshal(data)
		if err != nil {
			agentapi.WriteJSONLine(writer, agentapi.Response{OK: false, Error: "Respons agent tidak valid."})
			return
		}
		response.Data = encoded
	}
	if stream != nil {
		response.BodySize = stream.size
	}
	if err := agentapi.WriteJSONLine(writer, response); err != nil {
		return
	}
	if stream != nil {
		io.Copy(writer, io.LimitReader(stream, stream.size))
	}
}

type sizedStream struct {
	io.ReadCloser
	size int64
}

func userError(format string, args ...any) error {
	return &agentapi.Error{Message: fmt.Sprintf(format, args...)}
}

func (a *agent) dispatch(request agentapi.Request, body io.Reader) (any, *sizedStream, error) {
	switch request.Op {
	case "site.create":
		data, err := a.createSite(request)
		return data, nil, err
	case "site.delete":
		return nil, nil, a.deleteSite(request)
	case "site.status":
		data, err := a.siteStatus(request)
		return data, nil, err
	case "files.list", "files.mkdir", "files.delete", "files.rename", "files.extract", "files.put", "files.get",
		"files.touch", "files.copy", "files.compress", "files.repair":
		return a.fileOperation(request, body)
	case "db.create":
		data, err := a.createDatabase(request)
		return data, nil, err
	case "db.import", "db.export":
		data, err := a.databaseTransfer(request)
		return data, nil, err
	case "ssl.issue":
		data, err := a.issueCertificate(request)
		return data, nil, err
	case "sftp.set_key":
		data, err := a.setSFTPKey(request)
		return data, nil, err
	case "restore.snapshots":
		data, err := a.listSnapshots(request)
		return data, nil, err
	case "restore.site":
		data, err := a.restoreSite(request)
		return data, nil, err
	case "site.suspend":
		data, err := a.suspendSite(request)
		return data, nil, err
	case "site.hosts":
		data, err := a.setHosts(request)
		return data, nil, err
	case "site.rewrite":
		data, err := a.setRewrite(request)
		return data, nil, err
	case "site.php":
		data, err := a.setPHPVersion(request)
		return data, nil, err
	case "site.package":
		data, err := a.setSitePackage(request)
		return data, nil, err
	case "site.logs":
		data, err := a.siteLogs(request)
		return data, nil, err
	case "packages.set":
		data, err := a.setPackages(request)
		return data, nil, err
	case "php.versions":
		data, err := a.phpVersions(request)
		return data, nil, err
	case "cron.set":
		data, err := a.setCron(request)
		return data, nil, err
	case "git.set":
		data, err := a.setGit(request)
		return data, nil, err
	case "git.key":
		data, err := a.gitKey(request)
		return data, nil, err
	case "git.deploy":
		data, err := a.gitDeploy(request)
		return data, nil, err
	case "backup.list", "backup.get", "backup.now", "backup.delete", "backup.set", "backup.restore":
		return a.siteBackups(request)
	case "server.processes":
		data, err := a.processes(request)
		return data, nil, err
	case "server.services", "server.service":
		data, err := a.services(request)
		return data, nil, err
	case "server.health":
		data, err := a.serverHealth(request)
		return data, nil, err
	case "server.journal":
		data, err := a.serverJournal(request)
		return data, nil, err
	case "site.phpinfo", "site.phpini":
		data, err := a.phpSettings(request)
		return data, nil, err
	case "db.delete":
		data, err := a.deleteDatabase(request)
		return data, nil, err
	default:
		return nil, nil, userError("Operasi tidak dikenal.")
	}
}

func (a *agent) loadRegistry() (managed.Registry, error) {
	return managed.Load(a.registryPath)
}

func (a *agent) saveRegistry(registry managed.Registry) error {
	return managed.Save(a.registryPath, registry, a.peerGID)
}

func (a *agent) site(name string) (managed.Site, error) {
	if !managed.ValidAccount(name) {
		return managed.Site{}, userError("Website tidak valid.")
	}
	registry, err := a.loadRegistry()
	if err != nil {
		return managed.Site{}, err
	}
	site, ok := registry.Find(name)
	if !ok {
		return managed.Site{}, userError("Website tidak ditemukan.")
	}
	return site, nil
}
