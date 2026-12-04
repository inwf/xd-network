package main

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"flag"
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
	settings      *settings
	portal        *portalClient
	ipPortal      *portalClient
	logs          dailyLogs
	usingPortalIP bool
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
	for {
		cfg, _, ctx := a.settings.current()
		wait := time.Duration(cfg.Interval) * time.Second
		if cfg.Password != "" {
			start, end, paused := cfg.Schedule.window(time.Now())
			if paused {
				wait = time.Until(end)
			} else {
				a.check(ctx, cfg)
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
	update := func(message string, onlyOnChange bool) bool {
		return ctx.Err() == nil && a.update(configCtx, message, onlyOnChange)
	}

	store := a.settings.store
	publicOnline := a.portal.online(ctx)
	if publicOnline {
		update("公网连接正常", true)
		retry, err := store.loginRetry(ctx, cfg.Username)
		if err != nil {
			if ctx.Err() == nil {
				log.Print("读取登录退避状态失败，", err)
			}
			return
		}
		if retry.failures == 0 {
			return
		}
	}
	portal := a.portal
	preferIP := false
	ip, err := portal.status(ctx)
	defer func() {
		if a.usingPortalIP && !preferIP && portal == a.portal && ctx.Err() == nil && !errors.Is(err, errPortalUnavailable) {
			a.usingPortalIP = false
			a.writeLog("校园网认证域名恢复访问，改用域名 " + portalHost)
		}
	}()
	if a.switchToPortalIP(ctx, err) {
		portal = a.ipPortal
		ip, err = portal.status(ctx)
	}
	if until := gatewayLockUntil(err, time.Now()); until != 0 {
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		saveErr := store.recordGatewayLock(saveCtx, cfg.Username, until)
		cancel()
		if saveErr != nil {
			log.Print("保存登录限制失败，", saveErr)
		}
	}
	if err == nil && !ip.IsValid() {
		if clearErr := store.clearLoginRetry(ctx, cfg.Username, time.Now()); clearErr != nil && ctx.Err() == nil {
			log.Print("清除登录退避失败，", clearErr)
		}
	}
	if publicOnline {
		return
	}
	if err != nil {
		update("无法确认校园网认证状态，"+err.Error(), true)
		return
	}
	if !ip.IsValid() {
		update("公网检测失败，校园网认证仍在线", true)
		return
	}
	retry, reserved, err := store.reserveLogin(ctx, cfg.Username, time.Now())
	preferIP = retry.preferIP
	if err != nil {
		update("校园网认证离线，无法保存登录退避状态", true)
		return
	}
	if !reserved {
		update("校园网认证离线，等待下次登录", true)
		return
	}
	update("校园网认证离线，正在重新登录", false)
	if preferIP && portal == a.portal {
		a.usePortalIP()
		portal = a.ipPortal
		ip, err = portal.status(ctx)
	}
	submitted := false
	preferIP = false
	if err == nil && ip.IsValid() {
		args, prepareErr := portal.prepareLogin(ctx, cfg, ip)
		err = prepareErr
		if portal == a.portal && a.switchToPortalIP(ctx, err) {
			portal = a.ipPortal
			ip, err = portal.status(ctx)
			if err == nil && ip.IsValid() {
				args, err = portal.prepareLogin(ctx, cfg, ip)
			}
		}
		if err == nil && ip.IsValid() {
			submitted, err = portal.login(ctx, args)
			if errors.Is(err, errPortalUnavailable) && ctx.Err() == nil {
				domainFailed := portal == a.portal
				if domainFailed && a.switchToPortalIP(ctx, err) {
					portal = a.ipPortal
				}
				// 登录响应不确定时只查询状态。
				currentIP, statusErr := portal.status(ctx)
				if statusErr == nil {
					preferIP = domainFailed && portal == a.ipPortal && currentIP.IsValid()
					if !currentIP.IsValid() {
						err = nil
					}
				} else if gatewayLockUntil(statusErr, time.Now()) != 0 {
					err = statusErr
				}
			}
		}
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	now := time.Now()
	var saveErr error
	if !submitted && ctx.Err() != nil {
		saveErr = store.releaseLogin(saveCtx, cfg.Username, retry, now, err)
	} else {
		saveErr = store.finishLogin(saveCtx, cfg.Username, retry, now, err, preferIP)
	}
	if saveErr != nil {
		log.Print("保存登录退避结果失败，", saveErr)
	}
	cancel()
	if err != nil {
		update("重新登录失败，"+err.Error(), false)
		return
	}
	if !a.portal.online(ctx) {
		update("校园网认证在线，公网检测尚未通过", false)
		return
	}
	if update("公网连接正常", false) {
		a.writeLog("重新登录成功，公网连接已恢复")
	}
}

func (a *app) switchToPortalIP(ctx context.Context, err error) bool {
	if ctx.Err() != nil || !errors.Is(err, errPortalUnavailable) {
		return false
	}
	a.usePortalIP()
	return true
}

func (a *app) usePortalIP() {
	if !a.usingPortalIP {
		a.usingPortalIP = true
		a.writeLog("校园网认证域名访问失败，改用网关 IP " + portalIP)
	}
}

func (a *app) update(ctx context.Context, message string, onlyOnChange bool) bool {
	applied, changed := a.settings.record(ctx, message)
	if applied && (!onlyOnChange || changed) {
		a.writeLog(message)
	}
	return applied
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
