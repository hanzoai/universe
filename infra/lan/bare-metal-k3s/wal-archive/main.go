package main

import (
	"bytes"
	"compress/gzip"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type archiveStatus struct {
	LastOKSegment       string `json:"last_ok_segment"`
	LastOKAt            string `json:"last_ok_at"`
	ConsecutiveFailures int    `json:"consecutive_failures"`
	LastError           string `json:"last_error,omitempty"`
	LastErrorAt         string `json:"last_error_at,omitempty"`
	TotalArchived       int64  `json:"total_archived"`
}

type s3Creds struct {
	AccessKey string
	SecretKey string
	Region    string
}

func loadCreds(path string) s3Creds {
	c := s3Creds{
		AccessKey: strings.TrimSpace(os.Getenv("AWS_ACCESS_KEY_ID")),
		SecretKey: strings.TrimSpace(os.Getenv("AWS_SECRET_ACCESS_KEY")),
		Region:    strings.TrimSpace(os.Getenv("AWS_REGION")),
	}
	if c.Region == "" {
		c.Region = "us-east-1"
	}
	if path != "" {
		if b, err := os.ReadFile(path); err == nil {
			for _, line := range strings.Split(string(b), "\n") {
				line = strings.TrimSpace(line)
				if line == "" || strings.HasPrefix(line, "#") {
					continue
				}
				k, v, ok := strings.Cut(line, "=")
				if !ok {
					continue
				}
				k, v = strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"'`)
				switch k {
				case "AWS_ACCESS_KEY_ID", "S3_ACCESS_KEY":
					c.AccessKey = v
				case "AWS_SECRET_ACCESS_KEY", "S3_SECRET_KEY":
					c.SecretKey = v
				case "AWS_REGION":
					if v != "" {
						c.Region = v
					}
				}
			}
		}
	}
	return c
}

type sigV4Transport struct {
	base  http.RoundTripper
	creds s3Creds
}

func (t *sigV4Transport) RoundTrip(orig *http.Request) (*http.Response, error) {
	if t.creds.AccessKey == "" || t.creds.SecretKey == "" {
		return t.base.RoundTrip(orig)
	}
	req := orig.Clone(orig.Context())
	var payload []byte
	if req.Body != nil {
		var err error
		payload, err = io.ReadAll(req.Body)
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
		req.Body = io.NopCloser(bytes.NewReader(payload))
		req.ContentLength = int64(len(payload))
	}
	sum := sha256.Sum256(payload)
	payloadHash := hex.EncodeToString(sum[:])

	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	region := t.creds.Region
	if region == "" {
		region = "us-east-1"
	}

	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)

	host := req.Host
	if host == "" {
		host = req.URL.Host
	}

	// Build canonical headers (host + x-amz-* sorted lowercase).
	hdrMap := map[string]string{"host": strings.TrimSpace(host)}
	for k, vals := range req.Header {
		lk := strings.ToLower(k)
		if lk == "content-type" || strings.HasPrefix(lk, "x-amz-") {
			hdrMap[lk] = strings.TrimSpace(strings.Join(vals, ","))
		}
	}
	hdrNames := make([]string, 0, len(hdrMap))
	for k := range hdrMap {
		hdrNames = append(hdrNames, k)
	}
	sort.Strings(hdrNames)
	var canonHeaders strings.Builder
	for _, k := range hdrNames {
		canonHeaders.WriteString(k)
		canonHeaders.WriteByte(':')
		canonHeaders.WriteString(hdrMap[k])
		canonHeaders.WriteByte('\n')
	}
	signedHeaders := strings.Join(hdrNames, ";")

	// Canonical query string (sorted by parameter name).
	q := req.URL.Query()
	qKeys := make([]string, 0, len(q))
	for k := range q {
		qKeys = append(qKeys, k)
	}
	sort.Strings(qKeys)
	var qParts []string
	for _, k := range qKeys {
		vals := append([]string(nil), q[k]...)
		sort.Strings(vals)
		for _, v := range vals {
			qParts = append(qParts, awsEscape(k)+"="+awsEscape(v))
		}
	}
	canonQuery := strings.Join(qParts, "&")
	canonURI := req.URL.EscapedPath()
	if canonURI == "" {
		canonURI = "/"
	}

	canonReq := strings.Join([]string{
		req.Method,
		canonURI,
		canonQuery,
		canonHeaders.String(),
		signedHeaders,
		payloadHash,
	}, "\n")

	crSum := sha256.Sum256([]byte(canonReq))
	scope := fmt.Sprintf("%s/%s/s3/aws4_request", dateStamp, region)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		hex.EncodeToString(crSum[:]),
	}, "\n")

	kDate := hmacSHA256([]byte("AWS4"+t.creds.SecretKey), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, "s3")
	kSigning := hmacSHA256(kService, "aws4_request")
	sig := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))

	auth := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		t.creds.AccessKey, scope, signedHeaders, sig)
	req.Header.Set("Authorization", auth)
	return t.base.RoundTrip(req)
}

func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

func awsEscape(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

func httpClient(creds s3Creds) *http.Client {
	return &http.Client{
		Timeout:   30 * time.Second,
		Transport: &sigV4Transport{base: http.DefaultTransport, creds: creds},
	}
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: hanzo-wal-archive <archive|restore|prune> [flags]")
		os.Exit(2)
	}
	sub := os.Args[1]
	args := os.Args[2:]
	var err error
	switch sub {
	case "archive":
		err = cmdArchive(args)
	case "restore":
		err = cmdRestore(args)
	case "prune":
		err = cmdPrune(args)
	default:
		err = fmt.Errorf("unknown subcommand %q", sub)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "hanzo-wal-archive %s: %v\n", sub, err)
		os.Exit(1)
	}
}

func objectURL(bucket, prefix, key string) string {
	b := strings.TrimRight(bucket, "/")
	p := strings.Trim(prefix, "/")
	k := strings.TrimLeft(key, "/")
	if p == "" {
		return b + "/" + k
	}
	return b + "/" + p + "/" + k
}

func loadStatus(path string) archiveStatus {
	var st archiveStatus
	if path == "" {
		return st
	}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	return st
}

func saveStatus(path string, st archiveStatus) {
	if path == "" {
		return
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err == nil {
		_ = os.Rename(tmp, path)
	}
}

func recordArchiveResult(statusPath, seg string, err error) {
	if statusPath == "" {
		return
	}
	st := loadStatus(statusPath)
	now := time.Now().UTC().Format(time.RFC3339)
	if err == nil {
		st.LastOKSegment = seg
		st.LastOKAt = now
		st.ConsecutiveFailures = 0
		st.LastError = ""
		st.TotalArchived++
	} else {
		st.ConsecutiveFailures++
		st.LastError = err.Error()
		st.LastErrorAt = now
	}
	saveStatus(statusPath, st)
}

func cmdArchive(args []string) error {
	fs := flag.NewFlagSet("archive", flag.ContinueOnError)
	src := fs.String("src", "", "path to WAL file (%p)")
	name := fs.String("name", "", "WAL filename (%f)")
	bucket := fs.String("bucket", "http://10.0.0.57:9000/hanzo-sql-backups", "S3 bucket base URL")
	prefix := fs.String("prefix", "wal", "key prefix inside bucket")
	credsFile := fs.String("creds", "", "optional path to KEY=VALUE S3 credentials file")
	statusPath := fs.String("status", "", "optional JSON status file for monitoring")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *src == "" || *name == "" {
		return errors.New("--src and --name are required")
	}
	err := archiveSegment(httpClient(loadCreds(*credsFile)), *src, *name, *bucket, *prefix)
	recordArchiveResult(*statusPath, *name, err)
	return err
}

func archiveSegment(client *http.Client, src, name, bucket, prefix string) error {
	rawBytes, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("read %s: %w", src, err)
	}
	rawSum := sha256.Sum256(rawBytes)
	rawHex := hex.EncodeToString(rawSum[:])

	var gzBuf bytes.Buffer
	gzw, err := gzip.NewWriterLevel(&gzBuf, gzip.BestSpeed)
	if err != nil {
		return err
	}
	if _, err := gzw.Write(rawBytes); err != nil {
		return err
	}
	if err := gzw.Close(); err != nil {
		return err
	}
	gzBytes := gzBuf.Bytes()
	gzSum := sha256.Sum256(gzBytes)
	gzHex := hex.EncodeToString(gzSum[:])

	segURL := objectURL(bucket, prefix, name+".gz")
	metaURL := objectURL(bucket, prefix, name+".gz.sha256")
	sidecar := fmt.Sprintf("%s %s %d\n", gzHex, rawHex, len(rawBytes))

	// Idempotency check: if segment + sidecar already exist with matching raw SHA-256,
	// return success without overwriting; if raw SHA-256 differs, fail loudly!
	if headResp, herr := client.Head(segURL); herr == nil {
		_ = headResp.Body.Close()
		if headResp.StatusCode == http.StatusOK {
			if mResp, merr := client.Get(metaURL); merr == nil {
				mb, _ := io.ReadAll(mResp.Body)
				_ = mResp.Body.Close()
				if mResp.StatusCode == http.StatusOK {
					fields := strings.Fields(string(mb))
					if len(fields) >= 2 {
						if fields[1] == rawHex {
							return nil
						}
						return fmt.Errorf("divergent WAL already archived for %s: remote_raw=%s local_raw=%s", name, fields[1], rawHex)
					}
				}
			}
		}
	}

	// Upload compressed WAL segment.
	req, err := http.NewRequest(http.MethodPut, segURL, bytes.NewReader(gzBytes))
	if err != nil {
		return err
	}
	req.ContentLength = int64(len(gzBytes))
	req.Header.Set("Content-Type", "application/gzip")
	req.Header.Set("X-Amz-Meta-Sha256", gzHex)
	req.Header.Set("X-Amz-Meta-Raw-Sha256", rawHex)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("put %s: %w", segURL, err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("put %s: status %d: %s", segURL, resp.StatusCode, strings.TrimSpace(string(body)))
	}

	// Upload checksum sidecar.
	mreq, err := http.NewRequest(http.MethodPut, metaURL, strings.NewReader(sidecar))
	if err != nil {
		return err
	}
	mreq.ContentLength = int64(len(sidecar))
	mreq.Header.Set("Content-Type", "text/plain")
	mresp, err := client.Do(mreq)
	if err != nil {
		return fmt.Errorf("put %s: %w", metaURL, err)
	}
	mbody, _ := io.ReadAll(mresp.Body)
	_ = mresp.Body.Close()
	if mresp.StatusCode < 200 || mresp.StatusCode >= 300 {
		return fmt.Errorf("put %s: status %d: %s", metaURL, mresp.StatusCode, strings.TrimSpace(string(mbody)))
	}

	// Verify upload via HEAD length match before acknowledging to PostgreSQL.
	vresp, err := client.Head(segURL)
	if err != nil {
		return fmt.Errorf("verify head %s: %w", segURL, err)
	}
	_ = vresp.Body.Close()
	if vresp.StatusCode != http.StatusOK || vresp.ContentLength != int64(len(gzBytes)) {
		return fmt.Errorf("verify head %s: status=%d len=%d want=%d", segURL, vresp.StatusCode, vresp.ContentLength, len(gzBytes))
	}
	return nil
}

func cmdRestore(args []string) error {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	name := fs.String("name", "", "WAL filename (%f)")
	dest := fs.String("dest", "", "destination path (%p)")
	bucket := fs.String("bucket", "http://10.0.0.57:9000/hanzo-sql-backups", "S3 bucket base URL")
	prefix := fs.String("prefix", "wal", "key prefix inside bucket")
	credsFile := fs.String("creds", "", "optional path to KEY=VALUE S3 credentials file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *name == "" || *dest == "" {
		return errors.New("--name and --dest are required")
	}
	return restoreSegment(httpClient(loadCreds(*credsFile)), *name, *dest, *bucket, *prefix)
}

func restoreSegment(client *http.Client, name, dest, bucket, prefix string) error {
	segURL := objectURL(bucket, prefix, name+".gz")
	metaURL := objectURL(bucket, prefix, name+".gz.sha256")

	resp, err := client.Get(segURL)
	if err != nil {
		return fmt.Errorf("get %s: %w", segURL, err)
	}
	gzBytes, rerr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("not found: %s", name)
	}
	if rerr != nil || resp.StatusCode != http.StatusOK {
		return fmt.Errorf("get %s: status=%d err=%v", segURL, resp.StatusCode, rerr)
	}

	var wantGz, wantRaw string
	var wantLen int64 = -1
	if mresp, merr := client.Get(metaURL); merr == nil {
		mb, _ := io.ReadAll(mresp.Body)
		_ = mresp.Body.Close()
		if mresp.StatusCode == http.StatusOK {
			fields := strings.Fields(string(mb))
			if len(fields) >= 2 {
				wantGz, wantRaw = fields[0], fields[1]
			}
			if len(fields) >= 3 {
				if n, perr := strconv.ParseInt(fields[2], 10, 64); perr == nil {
					wantLen = n
				}
			}
		}
	}
	if wantGz != "" {
		gotGz := sha256.Sum256(gzBytes)
		if hex.EncodeToString(gotGz[:]) != wantGz {
			return fmt.Errorf("compressed checksum mismatch for %s", name)
		}
	}

	gzr, err := gzip.NewReader(bytes.NewReader(gzBytes))
	if err != nil {
		return fmt.Errorf("gunzip %s: %w", name, err)
	}
	rawBytes, err := io.ReadAll(gzr)
	_ = gzr.Close()
	if err != nil {
		return fmt.Errorf("decompress %s: %w", name, err)
	}
	if wantLen >= 0 && int64(len(rawBytes)) != wantLen {
		return fmt.Errorf("size mismatch for %s: got %d want %d", name, len(rawBytes), wantLen)
	}
	if wantRaw != "" {
		gotRaw := sha256.Sum256(rawBytes)
		if hex.EncodeToString(gotRaw[:]) != wantRaw {
			return fmt.Errorf("uncompressed checksum mismatch for %s", name)
		}
	}

	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return err
	}
	tmp := dest + ".restore.tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(rawBytes); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dest)
}

type listBucketResult struct {
	Contents []struct {
		Key          string `xml:"Key"`
		LastModified string `xml:"LastModified"`
	} `xml:"Contents"`
	IsTruncated           bool   `xml:"IsTruncated"`
	NextContinuationToken string `xml:"NextContinuationToken"`
}

func cmdPrune(args []string) error {
	fs := flag.NewFlagSet("prune", flag.ContinueOnError)
	bucket := fs.String("bucket", "http://10.0.0.57:9000/hanzo-sql-backups", "S3 bucket base URL")
	prefix := fs.String("prefix", "wal", "key prefix inside bucket")
	credsFile := fs.String("creds", "", "optional path to KEY=VALUE S3 credentials file")
	retainDays := fs.Int("retain-days", 14, "delete WAL archives older than this many days")
	minKeep := fs.Int("min-keep", 128, "always keep at least this many newest WAL objects")
	if err := fs.Parse(args); err != nil {
		return err
	}
	deleted, err := pruneSegments(httpClient(loadCreds(*credsFile)), *bucket, *prefix, time.Duration(*retainDays)*24*time.Hour, *minKeep)
	if err != nil {
		return err
	}
	fmt.Printf("pruned=%d\n", deleted)
	return nil
}

func pruneSegments(client *http.Client, bucket, prefix string, maxAge time.Duration, minKeep int) (int, error) {
	type item struct {
		key string
		mod time.Time
	}
	var all []item
	token := ""
	p := strings.Trim(prefix, "/") + "/"
	for {
		u := strings.TrimRight(bucket, "/") + "/?list-type=2&prefix=" + url.QueryEscape(p)
		if token != "" {
			u += "&continuation-token=" + url.QueryEscape(token)
		}
		resp, err := client.Get(u)
		if err != nil {
			return 0, err
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return 0, fmt.Errorf("list %s: status %d", u, resp.StatusCode)
		}
		var res listBucketResult
		if err := xml.Unmarshal(body, &res); err != nil {
			return 0, fmt.Errorf("parse list xml: %w", err)
		}
		for _, c := range res.Contents {
			t, _ := time.Parse(time.RFC3339, c.LastModified)
			if t.IsZero() {
				t, _ = time.Parse(time.RFC3339Nano, c.LastModified)
			}
			all = append(all, item{key: c.Key, mod: t})
		}
		if !res.IsTruncated || res.NextContinuationToken == "" {
			break
		}
		token = res.NextContinuationToken
	}

	sort.Slice(all, func(i, j int) bool { return all[i].mod.Before(all[j].mod) })
	cutoff := time.Now().UTC().Add(-maxAge)
	deleted := 0
	keepFrom := len(all) - minKeep
	if keepFrom < 0 {
		keepFrom = 0
	}
	for i := 0; i < keepFrom; i++ {
		if all[i].mod.IsZero() || !all[i].mod.Before(cutoff) {
			continue
		}
		delURL := strings.TrimRight(bucket, "/") + "/" + strings.TrimLeft(all[i].key, "/")
		req, _ := http.NewRequest(http.MethodDelete, delURL, nil)
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				deleted++
			}
		}
	}
	return deleted, nil
}
