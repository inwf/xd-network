package main

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

//go:embed index.html
var pageHTML string

//go:embed assets
var pageAssets embed.FS

var pageTemplate = template.Must(template.New("settings").Parse(pageHTML))

type pageData struct {
	Username    string
	Carrier     string
	Interval    int
	PasswordSet bool
	Status      string
	CheckedAt   string
	Schedule    detectionSchedule
	RetryAt     string
	Message     string
	Error       bool
}

type app struct {
	settings         *settings
	portal           *portalClient
	ipPortal         *portalClient
	logs             dailyLogs
	publicProbeState publicProbeState
}

func main() {
	port := flag.Int("port", 1124, "Web 页面端口")
	dataDir := flag.String("data", "./data", "数据目录")
	flag.Parse()
	if flag.NArg() > 0 {
		terminalDataDir := "/data"
		flag.Visit(func(option *flag.Flag) {
			if option.Name == "data" {
				terminalDataDir = *dataDir
			}
		})
		if err := runTerminalCommand(terminalDataDir, flag.Args()); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *port < 1 || *port > 65535 {
		log.Fatal("Web 页面端口须在 1 至 65535 之间")
	}
	if err := os.MkdirAll(*dataDir, 0700); err != nil {
		log.Fatal(err)
	}
	if err := os.Chmod(*dataDir, 0700); err != nil {
		log.Fatal(err)
	}
	dataDirLock, err := lockDataDir(*dataDir)
	if err != nil {
		log.Fatal(err)
	}
	defer dataDirLock.Close()
	logs := dailyLogs(*dataDir)
	if err := logs.prune(time.Now()); err != nil {
		log.Fatal(err)
	}
	root, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	settings, err := openSettings(root, *dataDir)
	if err != nil {
		log.Fatal(err)
	}
	defer settings.store.db.Close()
	service := &app{
		settings: settings,
		portal:   newPortalClient(portalURL, ""),
		ipPortal: newPortalClient("https://"+portalIP, portalHost),
		logs:     logs,
	}
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(*port))
	listener, err := net.Listen("tcp4", address)
	if err != nil {
		log.Fatal(err)
	}
	defer listener.Close()
	loginListener, err := listenForTerminalLogin(dataDirLock)
	if err != nil {
		log.Fatal(err)
	}
	defer loginListener.Close()
	handler := http.NewServeMux()
	handler.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		message := ""
		if r.URL.Query().Get("saved") == "1" {
			message = "设置已保存。"
		}
		service.render(w, r.Context(), http.StatusOK, message)
	})
	handler.HandleFunc("POST /settings", service.save)
	handler.HandleFunc("GET /terminal/settings", terminalOnly(service.getTerminalSettings))
	handler.HandleFunc("POST /terminal/interval", terminalOnly(service.setTerminalInterval))
	handler.Handle("GET /assets/{file}", http.FileServer(http.FS(pageAssets)))
	server := &http.Server{
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      5 * time.Second,
		IdleTimeout:       15 * time.Second,
		MaxHeaderBytes:    16 << 10,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			host, _, err := net.SplitHostPort(r.Host)
			if err != nil || (host != "127.0.0.1" && host != "localhost") {
				http.Error(w, "请使用本地地址访问设置页面", http.StatusForbidden)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; font-src 'self'; img-src 'self'; form-action 'self'; frame-ancestors 'none'")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			handler.ServeHTTP(w, r)
		}),
	}
	if err := logs.append("服务启动，设置页面监听 http://" + address); err != nil {
		log.Fatal(err)
	}
	monitorDone := make(chan struct{})
	go func() {
		defer close(monitorDone)
		service.monitor(root)
	}()
	go service.maintenance(root)
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		<-root.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			log.Print(err)
		}
	}()
	go func() {
		if err := server.Serve(loginListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	<-closed
	<-monitorDone
}

func (a *app) save(response http.ResponseWriter, request *http.Request) {
	origin := request.Header.Get("Origin")
	fetchSite := request.Header.Get("Sec-Fetch-Site")
	if (origin != "" && origin != "http://"+request.Host) || (fetchSite != "" && fetchSite != "same-origin") {
		http.Error(response, "请从设置页面提交表单", http.StatusForbidden)
		return
	}
	request.Body = http.MaxBytesReader(response, request.Body, 8192)
	if err := request.ParseForm(); err != nil {
		http.Error(response, "表单格式错误", http.StatusBadRequest)
		return
	}
	message, err := a.settings.save(request.Context(), request.PostForm)
	if err != nil {
		a.writeLog("保存配置失败，检查数据目录权限和可用空间")
		http.Error(response, "保存配置失败", http.StatusInternalServerError)
		return
	}
	if message != "" {
		a.render(response, request.Context(), http.StatusBadRequest, message)
		return
	}
	http.Redirect(response, request, "/?saved=1", http.StatusSeeOther)
}

func (a *app) render(response http.ResponseWriter, ctx context.Context, statusCode int, message string) {
	cfg, status, _ := a.settings.current()
	data := pageData{
		Username: cfg.Username, Carrier: cfg.Carrier, Interval: cfg.Interval,
		PasswordSet: cfg.Password != "", Status: status.Message, Message: message,
		Schedule: cfg.Schedule, Error: statusCode >= 400,
	}
	if data.PasswordSet {
		now := time.Now()
		if _, end, paused := cfg.Schedule.window(now); paused {
			data.Status = "检测暂停至 " + end.Format(dateTimeLayout)
		}
		retry, err := a.settings.store.loginRetry(ctx, cfg.Username)
		if err != nil {
			http.Error(response, "无法读取登录退避状态", http.StatusInternalServerError)
			return
		}
		if until := retry.blockedUntil(now); !until.IsZero() {
			if _, end, paused := cfg.Schedule.window(until); paused {
				until = end
			}
			data.RetryAt = until.In(beijing).Format(dateTimeLayout + ":05")
		}
	}
	if !status.At.IsZero() {
		data.CheckedAt = status.At.In(beijing).Format("2006-01-02 15:04:05")
	}
	var output bytes.Buffer
	if err := pageTemplate.Execute(&output, data); err != nil {
		http.Error(response, "页面渲染失败", http.StatusInternalServerError)
		return
	}
	response.Header().Set("Content-Type", "text/html; charset=utf-8")
	response.WriteHeader(statusCode)
	output.WriteTo(response)
}

func (a *app) monitor(root context.Context) {
	var pauseUntil time.Time
	var failedChecks int
	for {
		cfg, _, ctx := a.settings.current()
		wait := time.Duration(cfg.Interval) * time.Second
		if cfg.Password != "" {
			start, end, paused := cfg.Schedule.window(time.Now())
			if paused {
				if !end.Equal(pauseUntil) {
					a.writeLog("按设置暂停检测，预计恢复时间 " + end.Format(time.RFC3339))
					pauseUntil = end
				}
				wait = time.Until(end)
			} else {
				if !pauseUntil.IsZero() {
					a.writeLog("恢复网络检测")
					pauseUntil = time.Time{}
				}
				a.check(ctx, cfg)
				now := time.Now()
				if a.publicProbeState == publicProbeOnline {
					failedChecks = 0
				} else if a.publicProbeState == publicProbeOffline && ctx.Err() == nil && (start.IsZero() || now.Before(start)) {
					failedChecks = min(failedChecks+1, len(networkRecheckDelays))
					retry, err := a.settings.store.loginRetry(ctx, cfg.Username)
					if err != nil && ctx.Err() == nil {
						a.writeLog("读取登录等待时间失败，" + err.Error())
					}
					next := networkRecheckAt(now, wait, failedChecks, retry.blockedUntil(now))
					if !start.IsZero() && !next.Before(start) {
						a.writeLog("暂停时段结束后复查网络，预计复查时间 " + end.Format(time.RFC3339))
					} else {
						seconds := (next.Sub(now) + time.Second - 1) / time.Second
						a.writeLog(fmt.Sprintf("%d 秒后复查网络（%s）", seconds, next.In(beijing).Format(time.RFC3339)))
					}
					wait = time.Until(next)
				}
				if !start.IsZero() {
					wait = min(wait, time.Until(start))
				}
			}
		}
		timer := time.NewTimer(wait)
		select {
		case <-root.Done():
			timer.Stop()
			return
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (a *app) check(configCtx context.Context, cfg config) {
	start, _, paused := cfg.Schedule.window(time.Now())
	if paused || configCtx.Err() != nil {
		return
	}
	ctx := configCtx
	if !start.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(configCtx, start)
		defer cancel()
	}
	update := func(message string) {
		if ctx.Err() == nil {
			a.settings.record(configCtx, message)
		}
	}

	store := a.settings.store
	wasOnline := a.publicProbeState == publicProbeOnline
	publicOnline := a.probeConnection(ctx, "公网探测")
	if ctx.Err() != nil {
		return
	}
	if publicOnline {
		update("公网连接正常")
		retry, err := store.loginRetry(ctx, cfg.Username)
		if err != nil {
			if ctx.Err() == nil {
				a.writeLog("读取登录退避状态失败，" + err.Error())
			}
			return
		}
		if retry.failures == 0 {
			return
		}
	}
	portal := a.portal
	reportAuthStatus := !publicOnline || !wasOnline
	ip, err := a.queryAuth(ctx, portal, "查询认证状态", reportAuthStatus)
	if canTryGatewayIP(ctx, err) {
		portal = a.ipPortal
		ip, err = a.queryAuth(ctx, portal, "查询认证状态", reportAuthStatus)
	}
	if until := gatewayLockUntil(err, time.Now()); until != 0 {
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		saveErr := store.recordGatewayLock(saveCtx, cfg.Username, until)
		if saveErr != nil {
			a.writeLog("保存网关登录限制失败，" + saveErr.Error())
		} else {
			a.logStoredLoginWait(saveCtx, cfg, "网关限制登录")
		}
		cancel()
	}
	if err == nil && !ip.IsValid() {
		if clearErr := store.clearLoginRetry(ctx, cfg.Username, time.Now()); clearErr != nil && ctx.Err() == nil {
			a.writeLog("清除登录退避失败，" + clearErr.Error())
		}
	}
	if publicOnline {
		return
	}
	if err != nil {
		update("无法确认校园网认证状态，" + err.Error())
		a.writeLog("本轮跳过登录，无法确认校园网认证状态")
		return
	}
	if !ip.IsValid() {
		update("公网检测失败，校园网认证仍在线")
		a.writeLog("本轮跳过登录，校园网认证仍在线")
		return
	}
	now := time.Now()
	retry, reserved, err := store.reserveLogin(ctx, cfg.Username, now)
	if err != nil {
		update("校园网认证离线，无法保存登录退避状态")
		a.writeLog("本轮跳过登录，无法保存登录退避状态：" + err.Error())
		return
	}
	if !reserved {
		update("校园网认证离线，等待下次登录")
		a.logLoginWait("本轮跳过登录", retry.loginRetry, cfg.Schedule, now)
		return
	}
	update("校园网认证离线，正在重新登录")
	a.writeLog("开始准备校园网登录")
	if retry.preferIP && portal == a.portal {
		portal = a.ipPortal
		ip, err = a.queryAuth(ctx, portal, "登录前查询认证状态", true)
	}
	submitted := false
	preferIP := false
	if err == nil && ip.IsValid() {
		args, prepareErr := a.prepareAuth(ctx, portal, cfg, ip)
		err = prepareErr
		if portal == a.portal && canTryGatewayIP(ctx, err) {
			portal = a.ipPortal
			ip, err = a.queryAuth(ctx, portal, "登录前查询认证状态", true)
			if err == nil && ip.IsValid() {
				args, err = a.prepareAuth(ctx, portal, cfg, ip)
			}
		}
		if err == nil && ip.IsValid() {
			submitted, err = a.submitAuth(ctx, portal, args)
			if errors.Is(err, errPortalUnavailable) && ctx.Err() == nil {
				domainFailed := portal == a.portal
				if domainFailed && canTryGatewayIP(ctx, err) {
					portal = a.ipPortal
				}
				// 登录响应不确定时只查询状态。
				currentIP, statusErr := a.queryAuth(ctx, portal, "登录响应异常后复查认证状态", true)
				if statusErr == nil {
					preferIP = domainFailed && portal == a.ipPortal && currentIP.IsValid()
					if !currentIP.IsValid() {
						err = nil
					}
				} else if gatewayLockUntil(statusErr, time.Now()) != 0 {
					err = statusErr
				}
			}
		} else if err != nil {
			a.writeLog("跳过提交登录请求，未完成登录准备")
		} else {
			a.writeLog("跳过提交登录请求，网关已确认在线")
		}
	} else if err != nil {
		a.writeLog("跳过提交登录请求，登录前查询失败")
	} else {
		a.writeLog("跳过提交登录请求，网关已确认在线")
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	now = time.Now()
	var saveErr error
	released := !submitted && ctx.Err() != nil
	if released {
		saveErr = store.releaseLogin(saveCtx, cfg.Username, retry, now, err)
	} else {
		saveErr = store.finishLogin(saveCtx, cfg.Username, retry, now, err, preferIP)
	}
	if saveErr != nil {
		a.writeLog("保存登录退避结果失败，" + saveErr.Error())
	} else if released {
		a.writeLog("本轮登录已取消，恢复此前的退避级别")
		a.logStoredLoginWait(saveCtx, cfg, "当前登录等待")
	} else if err != nil {
		a.logStoredLoginWait(saveCtx, cfg, "本轮登录流程失败")
	}
	cancel()
	if err != nil {
		update("重新登录失败，" + err.Error())
		return
	}
	if !a.probeConnection(ctx, "认证确认后的公网复测") {
		update("校园网认证在线，公网检测尚未通过")
		return
	}
	update("公网连接正常")
}

func canTryGatewayIP(ctx context.Context, err error) bool {
	return ctx.Err() == nil && errors.Is(err, errPortalUnavailable)
}

func (a *app) maintenance(root context.Context) {
	for {
		timer := time.NewTimer(untilMidnight())
		select {
		case <-root.Done():
			timer.Stop()
			return
		case <-timer.C:
			if err := a.logs.prune(time.Now()); err != nil {
				a.writeLog("清理日志失败: " + err.Error())
			}
		}
	}
}

func (a *app) writeLog(message string) {
	if err := a.logs.append(message); err != nil {
		log.Print("写入日志失败，", err)
	}
}
