package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"time"
)

const terminalURL = "http://127.0.0.1:1124"

type terminalSettings struct {
	Username string `json:"username"`
	Carrier  string `json:"carrier"`
	Interval int    `json:"interval"`
}

func newTerminalClient(dataDir string) *http.Client {
	path := filepath.Join(dataDir, loginSocket)
	dialer := &net.Dialer{}
	return &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", path)
			},
		},
		Timeout: 6 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func runTerminalCommand(dataDir string, args []string) error {
	client := newTerminalClient(dataDir)
	defer client.CloseIdleConnections()
	command := args[0]
	switch command {
	case "login", "info":
		if len(args) != 1 {
			return fmt.Errorf("用法：/xd-network %s", command)
		}
		if command == "login" {
			return loginFromTerminal(client)
		}
		return showTerminalInfo(client)
	case "set-interval":
		if len(args) != 2 {
			return errors.New("用法：/xd-network set-interval 秒数")
		}
		interval, err := parseDetectionInterval(args[1])
		if err != nil {
			return err
		}
		return saveTerminalInterval(client, interval)
	default:
		return fmt.Errorf("未知命令 %q。可用命令为 login、info 和 set-interval。", command)
	}
}

func showTerminalInfo(client *http.Client) error {
	response, err := client.Get(terminalURL + "/terminal/settings")
	if err != nil {
		return fmt.Errorf("无法连接正在运行的服务：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("读取当前设置失败（HTTP %d）", response.StatusCode)
	}
	var cfg terminalSettings
	if err := json.NewDecoder(response.Body).Decode(&cfg); err != nil {
		return fmt.Errorf("无法读取服务返回的设置：%w", err)
	}
	username := cfg.Username
	carrier := cfg.Carrier
	if username == "" {
		username, carrier = "未设置", "未设置"
	}
	fmt.Printf("校园网账号：%s\n运营商：%s\n检测间隔：%d 秒\n", username, carrier, cfg.Interval)
	return nil
}

func saveTerminalInterval(client *http.Client, interval int) error {
	response, err := client.PostForm(terminalURL+"/terminal/interval", url.Values{
		"interval": {strconv.Itoa(interval)},
	})
	if err != nil {
		return fmt.Errorf("无法连接正在运行的服务：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		return fmt.Errorf("保存检测间隔失败（HTTP %d）", response.StatusCode)
	}
	fmt.Printf("检测间隔已设为 %d 秒。\n", interval)
	return nil
}

func terminalOnly(handler http.HandlerFunc) http.HandlerFunc {
	return func(response http.ResponseWriter, request *http.Request) {
		if _, ok := request.Context().Value(http.LocalAddrContextKey).(*net.UnixAddr); !ok {
			http.NotFound(response, request)
			return
		}
		handler(response, request)
	}
}

func (a *app) getTerminalSettings(response http.ResponseWriter, _ *http.Request) {
	cfg, _, _ := a.settings.current()
	response.Header().Set("Content-Type", "application/json")
	json.NewEncoder(response).Encode(terminalSettings{
		Username: cfg.Username,
		Carrier:  carrierNames[cfg.Carrier],
		Interval: cfg.Interval,
	})
}

func (a *app) setTerminalInterval(response http.ResponseWriter, request *http.Request) {
	request.Body = http.MaxBytesReader(response, request.Body, 8192)
	if err := request.ParseForm(); err != nil {
		http.Error(response, "表单格式错误", http.StatusBadRequest)
		return
	}
	interval, err := parseDetectionInterval(request.PostForm.Get("interval"))
	if err != nil {
		http.Error(response, err.Error(), http.StatusBadRequest)
		return
	}
	if err := a.settings.setInterval(request.Context(), interval); err != nil {
		a.writeLog("保存检测间隔失败，检查数据目录权限和可用空间")
		http.Error(response, "保存检测间隔失败", http.StatusInternalServerError)
		return
	}
	response.WriteHeader(http.StatusNoContent)
}
