package main

import (
	"context"
	"fmt"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

type publicProbeState uint8

const (
	publicProbeUnknown publicProbeState = iota
	publicProbeOnline
	publicProbeOffline
)

func (a *app) probeConnection(ctx context.Context, operation string) bool {
	if ctx.Err() != nil {
		a.writeLog(fmt.Sprintf("跳过%s（%s），检测已取消", operation, probeURL))
		return false
	}
	if err := a.portal.probe(ctx); err != nil {
		if ctx.Err() != nil {
			a.writeLog(fmt.Sprintf("%s已取消（%s）", operation, probeURL))
			return false
		}
		a.publicProbeState = publicProbeOffline
		a.writeLog(fmt.Sprintf("%s失败（%s），%s", operation, probeURL, err))
		return false
	}
	switch a.publicProbeState {
	case publicProbeUnknown:
		a.writeLog(fmt.Sprintf("%s成功（%s，HTTP 204）", operation, probeURL))
	case publicProbeOffline:
		a.writeLog(fmt.Sprintf("公网连接恢复，%s成功（%s，HTTP 204）", operation, probeURL))
	}
	a.publicProbeState = publicProbeOnline
	return true
}

func (a *app) queryAuth(ctx context.Context, portal *portalClient, operation string, report bool) (netip.Addr, error) {
	ip, err := portal.status(ctx)
	if !report {
		return ip, err
	}
	target := portal.gatewayLabel()
	switch {
	case err != nil:
		a.writeLog(fmt.Sprintf("%s失败（%s），%s", operation, target, err))
	case ip.IsValid():
		a.writeLog(fmt.Sprintf("%s成功（%s），网关确认认证离线", operation, target))
	default:
		a.writeLog(fmt.Sprintf("%s成功（%s），网关确认认证在线", operation, target))
	}
	return ip, err
}

func (a *app) prepareAuth(ctx context.Context, portal *portalClient, cfg config, ip netip.Addr) (url.Values, error) {
	args, err := portal.prepareLogin(ctx, cfg, ip)
	if err != nil {
		a.writeLog(fmt.Sprintf("准备登录请求失败（%s），%s", portal.gatewayLabel(), err))
	}
	return args, err
}

func (a *app) submitAuth(ctx context.Context, portal *portalClient, args url.Values) (bool, error) {
	target := portal.gatewayLabel()
	a.writeLog(fmt.Sprintf("尝试提交登录请求（%s）", target))
	var requestWritten atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		WroteRequest: func(result httptrace.WroteRequestInfo) {
			if result.Err == nil {
				requestWritten.Store(true)
			}
		},
	})
	submitted, err := portal.login(ctx, args)
	switch {
	case err == nil:
		a.writeLog(fmt.Sprintf("登录请求已发送（%s），网关确认认证在线", target))
	case requestWritten.Load():
		a.writeLog(fmt.Sprintf("登录请求已发送（%s），%s", target, err))
	case submitted:
		a.writeLog(fmt.Sprintf("无法确认登录请求是否完整发送（%s），%s", target, err))
	default:
		a.writeLog(fmt.Sprintf("登录请求未发送（%s），%s", target, err))
	}
	return submitted, err
}

func (p *portalClient) gatewayLabel() string {
	host := strings.TrimPrefix(p.baseURL, "https://")
	if host == portalIP {
		return "网关 IP " + host
	}
	return "域名 " + host
}

func (a *app) logStoredLoginWait(ctx context.Context, cfg config, operation string) {
	retry, err := a.settings.store.loginRetry(ctx, cfg.Username)
	if err != nil {
		a.writeLog(operation + "，读取登录退避状态失败，" + err.Error())
		return
	}
	a.logLoginWait(operation, retry, cfg.Schedule, time.Now())
}

func (a *app) logLoginWait(operation string, retry loginRetry, schedule detectionSchedule, now time.Time) {
	details := []string{operation}
	if retry.retryAt > now.UnixMilli() && retry.failures > 0 {
		details = append(details, fmt.Sprintf("指数退避第 %d/%d 级", retry.failures, len(loginDelays)))
		if retry.pending {
			details = append(details, "上次登录结果尚未记录")
		}
		deadline := time.UnixMilli(retry.retryAt)
		details = append(details,
			fmt.Sprintf("剩余 %d 秒", (deadline.Sub(now)+time.Second-1)/time.Second),
			"退避截止 "+deadline.In(beijing).Format(time.RFC3339))
	}
	if retry.lockedUntil > now.UnixMilli() {
		details = append(details, "网关限制截止 "+time.UnixMilli(retry.lockedUntil).In(beijing).Format(time.RFC3339))
	}
	if until := retry.blockedUntil(now); !until.IsZero() {
		if _, end, paused := schedule.window(until); paused {
			until = end
		}
		details = append(details, "最早允许登录时间 "+until.In(beijing).Format(time.RFC3339))
	} else {
		details = append(details, "当前没有生效的登录退避或网关限制")
	}
	a.writeLog(strings.Join(details, "，"))
}
