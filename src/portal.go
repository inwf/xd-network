package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	portalHost = "w.xidian.edu.cn"
	portalURL  = "https://" + portalHost
	portalIP   = "10.255.44.33"
	probeURL   = "https://connect.rom.miui.com/generate_204"
	accessID   = "8"
	callback   = "xdNetwork"
)

var gatewayCode = regexp.MustCompile(`^(?:E[0-9]{4}|[1-9][0-9]{0,4})$`)
var errPortalUnavailable = errors.New("无法访问校园网网关")

type portalClient struct {
	baseURL string
	http    *http.Client
	auth    *http.Client
}

type gatewayReply struct {
	Error     string          `json:"error"`
	Message   string          `json:"error_msg"`
	Code      json.RawMessage `json:"ecode"`
	Success   string          `json:"suc_msg"`
	ClientIP  string          `json:"client_ip"`
	Challenge string          `json:"challenge"`
}

type gatewayRateLimit struct {
	until time.Time
}

func (*gatewayRateLimit) Error() string {
	return "校园网网关限制登录频率或暂时锁定账号"
}

func newPortalClient(baseURL, serverName string) *portalClient {
	dialer := &net.Dialer{Timeout: 4 * time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
			return dialer.DialContext(ctx, "tcp4", address)
		},
		TLSClientConfig:        &tls.Config{ServerName: serverName},
		MaxIdleConns:           2,
		IdleConnTimeout:        30 * time.Second,
		MaxResponseHeaderBytes: 32 << 10,
	}
	client := &http.Client{
		Timeout:   6 * time.Second,
		Transport: transport,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	authTransport := transport.Clone()
	// 登录使用 GET 接口，每次建立独立连接，避免 Transport 在复用连接上自动重试。
	authTransport.DisableKeepAlives = true
	authClient := *client
	authClient.Transport = authTransport
	return &portalClient{
		baseURL: baseURL,
		http:    client,
		auth:    &authClient,
	}
}

func (p *portalClient) probe(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, probeURL, nil)
	if err != nil {
		panic(err)
	}
	resp, err := p.http.Do(req)
	if err != nil {
		return errors.New(networkErrorMessage(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("收到 HTTP %d，预期 HTTP 204", resp.StatusCode)
	}
	return nil
}

func (p *portalClient) status(ctx context.Context) (netip.Addr, error) {
	reply, err := p.request(ctx, p.http, "rad_user_info", url.Values{})
	if err != nil {
		return netip.Addr{}, err
	}
	switch reply.Error {
	case "ok":
		return netip.Addr{}, nil
	case "not_online_error":
		ip, err := netip.ParseAddr(reply.ClientIP)
		if err != nil || !ip.Is4() || ip.IsUnspecified() {
			return netip.Addr{}, errors.New("网关未返回可用于认证的 IPv4 地址")
		}
		return ip, nil
	default:
		return netip.Addr{}, rejection("网关未能确认在线状态", reply.Code)
	}
}

func (p *portalClient) prepareLogin(ctx context.Context, cfg config, ip netip.Addr) (url.Values, error) {
	username := cfg.Username + cfg.Carrier
	challenge, err := p.request(ctx, p.http, "get_challenge", url.Values{
		"username": {username},
		"ip":       {ip.String()},
	})
	if err != nil {
		return nil, fmt.Errorf("获取认证令牌失败（%w）", err)
	}
	if challenge.Error != "ok" || challenge.Challenge == "" {
		return nil, rejection("网关未返回认证令牌", challenge.Code)
	}
	proof, err := credentialsForPortal(username, cfg.Password, ip.String(), challenge.Challenge)
	if err != nil {
		return nil, err
	}
	return url.Values{
		"action":       {"login"},
		"username":     {username},
		"password":     {"{MD5}" + proof.password},
		"info":         {proof.info},
		"chksum":       {proof.checksum},
		"ac_id":        {accessID},
		"ip":           {ip.String()},
		"n":            {"200"},
		"type":         {"1"},
		"os":           {"Linux"},
		"name":         {"Linux"},
		"double_stack": {"0"},
	}, nil
}

func (p *portalClient) login(ctx context.Context, args url.Values) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	var mayHaveSubmitted atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) {
			mayHaveSubmitted.Store(true)
		},
	})
	reply, err := p.request(ctx, p.auth, "srun_portal", args)
	if err != nil {
		return mayHaveSubmitted.Load(), fmt.Errorf("提交认证请求失败（%w）", err)
	}
	if reply.Error != "ok" && reply.Success != "login_ok" && reply.Error != "ip_already_online_error" {
		return true, rejection("网关拒绝登录", reply.Code)
	}
	return true, nil
}

func (p *portalClient) request(ctx context.Context, client *http.Client, endpoint string, args url.Values) (gatewayReply, error) {
	args.Set("callback", callback)
	args.Set("_", strconv.FormatInt(time.Now().UnixMilli(), 10))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+"/cgi-bin/"+endpoint+"?"+args.Encode(), nil)
	if err != nil {
		panic(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return gatewayReply{}, fmt.Errorf("%w，%s", errPortalUnavailable, networkErrorMessage(err))
	}
	defer resp.Body.Close()
	retryAfter := resp.Header.Get("Retry-After")
	if resp.StatusCode == http.StatusTooManyRequests ||
		(resp.StatusCode == http.StatusServiceUnavailable && retryAfter != "") {
		return gatewayReply{}, &gatewayRateLimit{until: retryAfterTime(retryAfter, time.Now())}
	}
	if resp.StatusCode != http.StatusOK {
		return gatewayReply{}, fmt.Errorf("%w，网关返回 HTTP %d", errPortalUnavailable, resp.StatusCode)
	}
	const maxBody = 128 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil || len(body) > maxBody {
		return gatewayReply{}, fmt.Errorf("%w，无法读取网关响应", errPortalUnavailable)
	}
	content, ok := bytes.CutPrefix(bytes.TrimSpace(body), []byte(callback+"("))
	if !ok {
		return gatewayReply{}, fmt.Errorf("%w，网关响应格式错误", errPortalUnavailable)
	}
	content = bytes.TrimSuffix(content, []byte(";"))
	content, ok = bytes.CutSuffix(content, []byte(")"))
	var reply gatewayReply
	if !ok || json.Unmarshal(content, &reply) != nil || reply.Error == "" {
		return gatewayReply{}, fmt.Errorf("%w，网关响应格式错误", errPortalUnavailable)
	}
	if reply.rateLimited() {
		return gatewayReply{}, &gatewayRateLimit{until: retryAfterTime(retryAfter, time.Now())}
	}
	return reply, nil
}

// HTTP 错误可能包含认证参数，只记录固定的错误描述。
func networkErrorMessage(err error) string {
	var dns *net.DNSError
	var network net.Error
	var certificate *tls.CertificateVerificationError
	var systemRoots x509.SystemRootsError
	var tlsHeader tls.RecordHeaderError
	switch {
	case errors.Is(err, context.Canceled):
		return "请求已取消"
	case errors.As(err, &dns):
		if dns.Timeout() {
			return "DNS 解析超时"
		}
		return "DNS 解析失败"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return "请求超时"
	case errors.As(err, &certificate), errors.As(err, &systemRoots):
		return "TLS 证书验证失败"
	case errors.As(err, &tlsHeader):
		return "TLS 握手失败"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "连接被拒绝"
	case errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH):
		return "网络不可达"
	case errors.Is(err, syscall.ECONNRESET):
		return "连接被重置"
	default:
		return "网络请求失败"
	}
}

func (r gatewayReply) rateLimited() bool {
	// 深澜网关使用 ecode 或 error_msg 返回认证限制。
	switch string(bytes.Trim(r.Code, `"`)) {
	case "E2532", "E2533", "E2534":
		return true
	}
	return r.Error == "SpeedLimitError" || r.Message == "SpeedLimitError"
}

func retryAfterTime(value string, now time.Time) time.Time {
	value = strings.TrimSpace(value)
	if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
		return now.Add(time.Duration(seconds) * time.Second)
	}
	until, _ := http.ParseTime(value)
	return until
}

func rejection(message string, rawCode json.RawMessage) error {
	code := string(bytes.Trim(rawCode, `"`))
	if gatewayCode.MatchString(code) {
		return fmt.Errorf("%s（%s）", message, code)
	}
	return errors.New(message)
}
