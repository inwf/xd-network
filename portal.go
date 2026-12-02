package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"time"
)

const (
	portalURL = "https://w.xidian.edu.cn"
	probeURL  = "https://connect.rom.miui.com/generate_204"
	accessID  = "8"
	callback  = "xdNetwork"
)

var gatewayCode = regexp.MustCompile(`^(?:E[0-9]{4}|[1-9][0-9]{0,4})$`)

type portalClient struct {
	http *http.Client
}

type gatewayReply struct {
	Error     string          `json:"error"`
	Code      json.RawMessage `json:"ecode"`
	Success   string          `json:"suc_msg"`
	ClientIP  string          `json:"client_ip"`
	Challenge string          `json:"challenge"`
}

func newPortalClient() *portalClient {
	dialer := &net.Dialer{Timeout: 4 * time.Second}
	return &portalClient{http: &http.Client{
		Timeout: 6 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
				return dialer.DialContext(ctx, "tcp4", address)
			},
			MaxIdleConns:           2,
			IdleConnTimeout:        30 * time.Second,
			MaxResponseHeaderBytes: 32 << 10,
		},
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

func (p *portalClient) online(ctx context.Context) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, probeURL, nil)
	if err != nil {
		panic(err)
	}
	resp, err := p.http.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusNoContent
}

func (p *portalClient) status(ctx context.Context) (netip.Addr, error) {
	reply, err := p.request(ctx, "rad_user_info", url.Values{})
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

func (p *portalClient) login(ctx context.Context, cfg config, ip netip.Addr) error {
	username := cfg.Username + cfg.Carrier
	challenge, err := p.request(ctx, "get_challenge", url.Values{
		"username": {username},
		"ip":       {ip.String()},
	})
	if err != nil {
		return fmt.Errorf("获取认证令牌失败（%w）", err)
	}
	if challenge.Error != "ok" || challenge.Challenge == "" {
		return rejection("网关未返回认证令牌", challenge.Code)
	}
	proof, err := credentialsForPortal(username, cfg.Password, ip.String(), challenge.Challenge)
	if err != nil {
		return err
	}
	reply, err := p.request(ctx, "srun_portal", url.Values{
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
	})
	if err != nil {
		return fmt.Errorf("提交认证请求失败（%w）", err)
	}
	if reply.Error != "ok" && reply.Success != "login_ok" && reply.Error != "ip_already_online_error" {
		return rejection("网关拒绝登录", reply.Code)
	}
	return nil
}

func (p *portalClient) request(ctx context.Context, endpoint string, args url.Values) (gatewayReply, error) {
	args.Set("callback", callback)
	args.Set("_", strconv.FormatInt(time.Now().UnixMilli(), 10))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, portalURL+"/cgi-bin/"+endpoint+"?"+args.Encode(), nil)
	if err != nil {
		panic(err)
	}
	resp, err := p.http.Do(req)
	if err != nil {
		// HTTP 错误可能包含查询参数，因此使用固定消息。
		return gatewayReply{}, errors.New("无法连接校园网网关")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return gatewayReply{}, fmt.Errorf("网关返回 HTTP %d", resp.StatusCode)
	}
	const maxBody = 128 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil || len(body) > maxBody {
		return gatewayReply{}, errors.New("无法读取网关响应")
	}
	content, ok := bytes.CutPrefix(bytes.TrimSpace(body), []byte(callback+"("))
	if !ok {
		return gatewayReply{}, errors.New("网关响应格式错误")
	}
	content = bytes.TrimSuffix(content, []byte(";"))
	content, ok = bytes.CutSuffix(content, []byte(")"))
	var reply gatewayReply
	if !ok || json.Unmarshal(content, &reply) != nil || reply.Error == "" {
		return gatewayReply{}, errors.New("网关响应格式错误")
	}
	return reply, nil
}

func rejection(message string, rawCode json.RawMessage) error {
	code := string(bytes.Trim(rawCode, `"`))
	if gatewayCode.MatchString(code) {
		return fmt.Errorf("%s（%s）", message, code)
	}
	return errors.New(message)
}
