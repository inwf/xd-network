package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

const loginSocket = "login.sock"

func lockDataDir(dataDir string) (*os.File, error) {
	dir, err := os.Open(dataDir)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		dir.Close()
		return nil, fmt.Errorf("无法锁定服务数据目录：%w", err)
	}
	return dir, nil
}

// 持有数据目录的锁时清理上次异常退出留下的 socket。
func listenForTerminalLogin(dataDir *os.File) (net.Listener, error) {
	// 通过目录描述符绑定 socket，避免数据目录的路径超过 Unix socket 的长度限制。
	path := fmt.Sprintf("/proc/self/fd/%d/%s", dataDir.Fd(), loginSocket)
	info, err := os.Lstat(path)
	if err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("终端登录路径已被占用：%s", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return net.Listen("unix", path)
}

func readTerminalCredentials() (string, string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", "", errors.New("请在交互式终端运行登录命令，例如使用 docker exec -it")
	}
	state, err := term.MakeRaw(fd)
	if err != nil {
		return "", "", err
	}
	defer term.Restore(fd, state)

	terminal := term.NewTerminal(struct {
		io.Reader
		io.Writer
	}{os.Stdin, os.Stdout}, "校园网账号：")
	username, err := terminal.ReadLine()
	if err != nil {
		return "", "", err
	}
	password, err := terminal.ReadPassword("校园网密码：")
	username = strings.TrimSpace(username)
	return username, password, err
}

func loginFromTerminal(dataDir string) error {
	username, password, err := readTerminalCredentials()
	if errors.Is(err, io.EOF) {
		return errors.New("已取消输入")
	}
	if err != nil {
		return err
	}
	cfg := config{Username: username, Password: password, Interval: defaultInterval}
	if message := cfg.validate(); message != "" {
		return errors.New(message)
	}

	path := filepath.Join(dataDir, loginSocket)
	dialer := &net.Dialer{}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", path)
		},
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		Timeout:   6 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	response, err := client.PostForm("http://127.0.0.1:1124/settings", url.Values{
		"username":  {cfg.Username},
		"password":  {cfg.Password},
		"interval":  {strconv.Itoa(cfg.Interval)},
		"check_now": {"1"},
	})
	if err != nil {
		return fmt.Errorf("无法向正在运行的服务提交登录设置：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusSeeOther {
		return fmt.Errorf("保存登录设置失败（HTTP %d）", response.StatusCode)
	}
	fmt.Println("登录设置已保存。服务会在检测到离线且允许重试时登录。")
	return nil
}
