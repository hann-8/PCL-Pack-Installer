package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"
)

const userAgent = "PCL Pack Installer/" + releaseVersion + " (Minecraft modpack installation)"

type downloader struct {
	client       *http.Client
	mirrorClient *http.Client
	mu           sync.Mutex
	dirs         map[string]bool
}

func newDownloader() *downloader {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = proxyForWindows()
	transport.MaxIdleConns = 48
	transport.MaxIdleConnsPerHost = 16
	transport.MaxConnsPerHost = 16
	transport.ResponseHeaderTimeout = 30 * time.Second
	client := &http.Client{
		Transport: transport,
		Timeout:   3 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" || len(via) >= 10 {
				return fmt.Errorf("无效的下载重定向")
			}
			if req.URL.Host != via[0].URL.Host {
				req.Header.Del("x-api-key")
			}
			return nil
		},
	}
	mirrorTransport := transport.Clone()
	mirrorTransport.DialContext = (&net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	mirrorTransport.TLSHandshakeTimeout = 8 * time.Second
	mirrorTransport.ResponseHeaderTimeout = 12 * time.Second
	mirrorClient := *client
	mirrorClient.Transport = mirrorTransport
	return &downloader{client: client, mirrorClient: &mirrorClient, dirs: make(map[string]bool)}
}

func proxyForWindows() func(*http.Request) (*url.URL, error) {
	// Match the Windows manual Internet Settings proxy when no environment proxy is configured.
	for _, key := range []string{"HTTPS_PROXY", "HTTP_PROXY", "https_proxy", "http_proxy"} {
		if os.Getenv(key) != "" {
			return http.ProxyFromEnvironment
		}
	}
	store := "Software\\Microsoft\\Windows\\CurrentVersion\\Internet Settings"
	enabled, _ := registryBytes(store, "ProxyEnable")
	if len(enabled) < 4 || enabled[0] == 0 {
		return http.ProxyFromEnvironment
	}
	server := registryText(store, "ProxyServer")
	var httpsProxy string
	for _, part := range strings.Split(server, ";") {
		protocol, value, spec := strings.Cut(part, "=")
		if !spec {
			httpsProxy = strings.TrimSpace(part)
		} else if strings.EqualFold(protocol, "https") {
			httpsProxy = strings.TrimSpace(value)
			break
		}
	}
	if httpsProxy == "" {
		return http.ProxyFromEnvironment
	}
	if !strings.Contains(httpsProxy, "://") {
		httpsProxy = "http://" + httpsProxy
	}
	proxy, err := url.Parse(httpsProxy)
	if err != nil || proxy.Host == "" {
		return http.ProxyFromEnvironment
	}
	bypass := strings.Split(registryText(store, "ProxyOverride"), ";")
	return func(req *http.Request) (*url.URL, error) {
		host := strings.ToLower(req.URL.Hostname())
		for _, pattern := range bypass {
			pattern = strings.ToLower(strings.TrimSpace(pattern))
			if (pattern == "<local>" && !strings.Contains(host, ".")) || host == "localhost" {
				return nil, nil
			}
			if matched, _ := path.Match(pattern, host); matched {
				return nil, nil
			}
		}
		return proxy, nil
	}
}

type httpStatus int

func (e httpStatus) Error() string { return fmt.Sprintf("HTTP %d", int(e)) }

func retryable(err error) bool {
	var status httpStatus
	if !errors.As(err, &status) {
		return true
	}
	return status == 408 || status == 429 || status >= 500
}

func (d *downloader) open(ctx context.Context, source downloadSource, body []byte, apiKey string) (*http.Response, error) {
	address, err := url.Parse(source.url)
	if err != nil || address.Scheme != "https" || address.Host == "" {
		return nil, fmt.Errorf("下载地址必须使用 HTTPS")
	}
	method := http.MethodGet
	if body != nil {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, address.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if apiKey != "" {
		req.Header.Set("x-api-key", apiKey)
	}
	client := d.client
	if source.mirror {
		client = d.mirrorClient
	}
	res, err := client.Do(req)
	if err != nil {
		var wrapped *url.Error
		if errors.As(err, &wrapped) {
			err = wrapped.Err
		}
		return nil, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		res.Body.Close()
		return nil, httpStatus(res.StatusCode)
	}
	return res, nil
}

func waitRetry(ctx context.Context, duration time.Duration) {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

func trySources(ctx context.Context, sources []downloadSource, retries int, use func(downloadSource) error) error {
	var failures []error
	for _, source := range sources {
		attempts := retries + 1
		if source.mirror {
			attempts = 1
		}
		var failure error
		for attempt := 0; attempt < attempts && ctx.Err() == nil; attempt++ {
			failure = use(source)
			if failure == nil {
				return nil
			}
			if !retryable(failure) || attempt+1 == attempts {
				break
			}
			waitRetry(ctx, time.Duration(attempt+1)*500*time.Millisecond)
		}
		if failure != nil {
			if address, err := url.Parse(source.url); err == nil && address.Host != "" {
				failure = fmt.Errorf("%s · %w", address.Hostname(), failure)
			}
			failures = append(failures, failure)
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if len(failures) == 0 {
		return fmt.Errorf("没有可用的下载地址")
	}
	return errors.Join(failures...)
}

func (d *downloader) read(ctx context.Context, sources []downloadSource, body []byte, key string, limit int64, accept func([]byte) error) error {
	return trySources(ctx, sources, 2, func(source downloadSource) error {
		response, err := d.open(ctx, source, body, key)
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
		response.Body.Close()
		if err != nil {
			return err
		}
		if int64(len(data)) > limit {
			return fmt.Errorf("下载的数据超出大小限制")
		}
		return accept(data)
	})
}

func decodeJSON(data []byte, dest any) error {
	return json.Unmarshal(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}), dest)
}

func (d *downloader) json(ctx context.Context, address string, payload any, key, expectedSHA1 string, dest any) error {
	var body []byte
	if payload != nil {
		var err error
		body, err = json.Marshal(payload)
		if err != nil {
			return err
		}
	}
	sources := downloadSources([]string{address}, body == nil && key == "")
	return d.read(ctx, sources, body, key, 32*1024*1024, func(data []byte) error {
		if expectedSHA1 != "" {
			actual := sha1.Sum(data)
			if !strings.EqualFold(hex.EncodeToString(actual[:]), expectedSHA1) {
				return fmt.Errorf("版本元数据校验失败")
			}
		}
		return decodeJSON(data, dest)
	})
}

type download struct {
	root, target, reuse string
	urls                []string
	size                int64
	checksum            string
	protectExisting     bool
}

var ioBuffers = sync.Pool{New: func() any { b := make([]byte, 128*1024); return &b }}

func copyData(dest io.Writer, source io.Reader) (int64, error) {
	buffer := ioBuffers.Get().(*[]byte)
	defer ioBuffers.Put(buffer)
	return io.CopyBuffer(dest, source, *buffer)
}

func checksumHash(checksum string) (hash.Hash, error) {
	if _, err := hex.DecodeString(checksum); err != nil {
		return nil, fmt.Errorf("无效的文件校验值")
	}
	switch len(checksum) {
	case 0:
		return nil, nil
	case 40:
		return sha1.New(), nil
	case 64:
		return sha256.New(), nil
	case 128:
		return sha512.New(), nil
	default:
		return nil, fmt.Errorf("不支持的文件校验值")
	}
}

func hashFile(path string, hash hash.Hash) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := copyData(hash, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func validJar(path string) bool {
	z, err := zip.OpenReader(path)
	if err != nil {
		return false
	}
	return z.Close() == nil
}

func (item download) matches(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || (item.size > 0 && info.Size() != item.size) {
		return false
	}
	if item.checksum == "" {
		return info.Size() > 0 && (!strings.EqualFold(filepath.Ext(item.target), ".jar") || validJar(path))
	}
	hash, err := checksumHash(item.checksum)
	if err != nil {
		return false
	}
	actual, err := hashFile(path, hash)
	return err == nil && strings.EqualFold(actual, item.checksum)
}

func (d *downloader) prepareDirectory(root, dir string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.dirs[dir] {
		return nil
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("目录超出安装位置 %s", dir)
	}
	if _, err := inside(root, rel); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	d.dirs[dir] = true
	return nil
}

func (item download) writePartial(partial string, reader io.Reader) error {
	f, err := os.OpenFile(partial, os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	sum, err := checksumHash(item.checksum)
	if err != nil {
		f.Close()
		return err
	}
	var dest io.Writer = f
	if sum != nil {
		dest = io.MultiWriter(f, sum)
	}
	if item.size > 0 {
		reader = io.LimitReader(reader, item.size+1)
	}
	count, writeErr := copyData(dest, reader)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	if (item.size > 0 && count != item.size) ||
		(sum != nil && !strings.EqualFold(hex.EncodeToString(sum.Sum(nil)), item.checksum)) ||
		(sum == nil && (count == 0 || strings.EqualFold(filepath.Ext(item.target), ".jar") && !validJar(partial))) {
		return fmt.Errorf("文件大小或校验值不符")
	}
	return os.Rename(partial, item.target)
}

func (d *downloader) fetch(ctx context.Context, item download) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if item.matches(item.target) {
		return nil
	}
	if item.protectExisting && regularFile(item.target) {
		return fmt.Errorf("与包内已有文件的内容冲突")
	}
	dir := filepath.Dir(item.target)
	if err := d.prepareDirectory(item.root, dir); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".pcl-part-")
	if err != nil {
		return err
	}
	partial := file.Name()
	defer os.Remove(partial)
	if err := file.Close(); err != nil {
		return err
	}
	lastErr := errors.New("没有可用的下载地址")
	if item.reuse != "" && item.checksum != "" {
		if prior, err := os.Open(item.reuse); err == nil {
			lastErr = item.writePartial(partial, prior)
			prior.Close()
			if lastErr == nil {
				return nil
			}
		} else {
			lastErr = fmt.Errorf("无法读取本地文件 · %w", err)
		}
	}
	if len(item.urls) == 0 {
		return lastErr
	}
	sources := downloadSources(item.urls, item.checksum != "")
	return trySources(ctx, sources, 1, func(source downloadSource) error {
		response, err := d.open(ctx, source, nil, "")
		if err != nil {
			return err
		}
		defer response.Body.Close()
		return item.writePartial(partial, response.Body)
	})
}

func (d *downloader) fetchAll(ctx context.Context, label string, downloads []download) error {
	unique := make(map[string]download, len(downloads))
	tasks := make([]download, 0, len(downloads))
	for _, item := range downloads {
		key := strings.ToLower(filepath.Clean(item.target))
		if prior, exists := unique[key]; exists {
			if !reflect.DeepEqual(item, prior) {
				return fmt.Errorf("多个文件使用了同一目标路径 %s", filepath.Base(item.target))
			}
			continue
		}
		unique[key] = item
		tasks = append(tasks, item)
	}
	if len(tasks) == 0 {
		return nil
	}
	fmt.Printf("%s · 共 %d 项\n", label, len(tasks))
	jobs := make(chan download, len(tasks))
	results := make(chan error)
	for _, item := range tasks {
		jobs <- item
	}
	close(jobs)
	for range min(16, len(tasks)) {
		go func() {
			for item := range jobs {
				err := d.fetch(ctx, item)
				if err != nil {
					err = fmt.Errorf("%s · %w", filepath.Base(item.target), err)
				}
				results <- err
			}
		}()
	}
	var failures []string
	for completed := 1; completed <= len(tasks); completed++ {
		if err := <-results; err != nil {
			failures = append(failures, err.Error())
		}
		if completed == len(tasks) || completed%max(25, len(tasks)/10) == 0 {
			fmt.Printf("  %s %d/%d\n", label, completed, len(tasks))
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(failures) > 0 {
		return fmt.Errorf("%s有 %d 项失败\n%s", label, len(failures), strings.Join(failures[:min(8, len(failures))], "\n"))
	}
	return nil
}
