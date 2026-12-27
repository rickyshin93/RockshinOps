package launcher

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"rockshinops/internal/devices"
	"rockshinops/internal/fileindex"
	"rockshinops/internal/localization"
	"rockshinops/internal/metrics"
)

type launcherAction struct {
	result LauncherResult
	run    func() error
}

func (l *Service) runQuickAction(id, action string) error {
	version := l.panelVersion.Load()
	l.shownMu.Lock()
	item, ok := l.actions[id]
	want := "open"
	if item.result.Kind == "conversion" {
		want = "copy"
	}
	if item.result.Confirmation != "" {
		want = "confirm"
	}
	if !ok || action != want || item.run == nil {
		l.shownMu.Unlock()
		return errors.New(localization.T("操作已变化，请重新搜索。"))
	}
	delete(l.actions, id)
	l.shownMu.Unlock()
	if err := item.run(); err != nil {
		return err
	}
	l.hideIfCurrent(version)
	return nil
}

// Explicit commands and conversions own the query. Device-name matches share
// the list with ordinary app and file results.
func (l *Service) quickActions(input string, version uint64) ([]launcherAction, bool, string) {
	t := localization.T
	if results, msg := launcherConversions(input, time.Now()); len(results) > 0 || msg != "" {
		var actions []launcherAction
		for _, r := range results {
			r.ID = fmt.Sprintf("quick:copy:%x", sha256.Sum256([]byte(r.Subtitle+"\x00"+r.Title)))
			actions = append(actions, launcherAction{r, func() error { return mygo.Clipboard.Write(transfer.TextData(r.Title)) }})
		}
		return actions, true, msg
	}
	q := strings.ToLower(strings.TrimSpace(input))
	cmd, arg, _ := strings.Cut(q, " ")
	arg = strings.TrimSpace(arg)
	if strings.HasPrefix(q, ":") {
		cmd, arg = "port", q[1:]
	}
	switch cmd {
	case "port", "端口", "kill", "quit", "进程", "强退", "退出进程":
		force := cmd != "quit" && cmd != "退出进程"
		if !force && runtime.GOOS == "windows" {
			return nil, true, t("Windows 暂不支持请求正常退出，请使用强制退出。")
		}
		if arg == "" {
			return nil, true, t("输入端口号、进程名或 PID。")
		}
		port := 0
		if cmd == "port" || cmd == "端口" {
			n, err := strconv.Atoi(strings.TrimPrefix(arg, ":"))
			if err != nil || n < 1 || n > 65535 {
				return nil, true, t("无效的监听端口。")
			}
			port = n
		}
		processes, err := metrics.ProcessIdentities()
		if err != nil {
			return nil, true, t("无法读取进程列表。")
		}
		var connections metrics.Connections
		if port != 0 {
			connections, err = metrics.ReadConnections(context.Background(), time.Duration(l.deps.ConnectionTimeoutSeconds)*time.Second, 0)
			if err != nil {
				return nil, true, err.Error()
			}
			connections.BindListeners(metrics.ProcessList{Items: processes})
		}
		items := l.processActions(processes, connections.Items, arg, port, force)
		if len(items) == 0 && port != 0 {
			return nil, true, t("没有找到可见的 TCP 监听进程。")
		}
		return items, true, connections.Warning
	}
	if runtime.GOOS != "darwin" {
		return nil, false, ""
	}
	switch q {
	case "awake", "keep awake", "keepawake", "保持唤醒", "唤醒", "防休眠":
		if l.deps.AwakeRunning == nil || l.deps.AwakeToggle == nil {
			return nil, true, t("无法保持唤醒")
		}
		supported, running := l.deps.AwakeRunning()
		if !supported {
			return nil, true, t("无法保持唤醒")
		}
		title, action, id := t("保持唤醒"), t("开启"), "start"
		if running {
			title, action, id = t("结束当前会话"), t("停止"), "stop"
		}
		sub := t("无限期")
		if running {
			sub = t("保持唤醒")
		}
		return []launcherAction{{LauncherResult{ID: "quick:awake:" + id, Kind: "awake", Title: title, Subtitle: sub, Action: action}, func() error {
			return l.deps.AwakeToggle(running)
		}}}, true, ""
	case "dark", "light", "theme", "appearance", "外观", "深色", "浅色", "切换外观", "深浅色":
		return systemAction("theme", t("切换系统深浅色"), toggleSystemAppearance), false, ""
	case "lock", "lock screen", "锁屏":
		return systemAction("lock", t("锁屏"), lockScreen), false, ""
	}
	bluetooth := cmd == "bt" || cmd == "bluetooth" || cmd == "蓝牙"
	if !bluetooth && utf8.RuneCountInString(q) < 2 || l.deps.Devices == nil {
		return nil, false, ""
	}
	state := l.bluetooth.Load()
	if state == nil {
		if !bluetooth {
			return nil, false, ""
		}
		bt, err := l.deps.Devices.PairedBluetooth()
		if err != nil {
			return nil, true, t("无法读取蓝牙设备。")
		}
		state = &bt
		l.storeBluetooth(version, state)
	}
	if bluetooth {
		q = arg
	}
	if state.Authorization != "allowed" || !state.Powered {
		if bluetooth {
			return nil, true, t("请在「设备」中允许蓝牙访问并开启蓝牙。")
		}
		return nil, false, ""
	}
	return l.bluetoothActions(*state, q), bluetooth, ""
}

func systemAction(kind, title string, run func() error) []launcherAction {
	return []launcherAction{{LauncherResult{ID: "quick:" + kind, Kind: kind, Title: title, Subtitle: "macOS", Action: localization.T("执行")}, run}}
}

func (l *Service) bluetoothActions(state devices.BluetoothState, q string) []launcherAction {
	t := localization.T
	var actions []launcherAction
	for _, d := range state.Devices {
		if q != "" && !strings.Contains(strings.ToLower(d.Name), q) && fileindex.ScoreText([]byte(q), d.Name) < 500 {
			continue
		}
		op, label := "connect", t("连接")
		if d.Connected {
			op, label = "disconnect", t("断开连接")
		}
		r := LauncherResult{ID: "quick:" + op + ":" + d.ID, Kind: "bluetooth", Title: d.Name, Subtitle: t("蓝牙") + " · " + d.ID, Action: label}
		actions = append(actions, launcherAction{r, func() error {
			_, err := l.deps.Devices.Act(op, d.ID, 0)
			l.bluetooth.Store(nil)
			if err != nil {
				return fmt.Errorf("%s %w", t("蓝牙操作失败，请检查设备状态和权限。"), err)
			}
			return nil
		}})
	}
	slices.SortStableFunc(actions, func(a, b launcherAction) int {
		return cmp.Compare(deviceNameRank(q, b.result.Title), deviceNameRank(q, a.result.Title))
	})
	return actions
}

func (l *Service) processActions(processes []metrics.Process, conns []metrics.Connection, arg string, port int, force bool) []launcherAction {
	t := localization.T
	listeners := map[int]metrics.Connection{}
	pid, pidErr := strconv.Atoi(arg)
	for _, c := range conns {
		if c.ListensOn(port) {
			listeners[c.PID] = c
		}
	}
	var actions []launcherAction
	add := func(p metrics.Process, addr string) {
		label := t("退出")
		if force {
			label = t("强制退出")
		}
		name := fmt.Sprintf("%s · PID %d", p.Name, p.PID)
		if port != 0 {
			name = fmt.Sprintf("%s · TCP %d", name, port)
		}
		r := LauncherResult{ID: fmt.Sprintf("quick:process:%d:%s:%d:%t", p.PID, p.Identity, port, force), Kind: "process", Title: name, Subtitle: addr, Action: label}
		if p.PID <= 1 || p.PID == os.Getpid() || p.Name == "" || p.Identity == "" || p.Identity == "0" {
			r.Action = ""
			r.Subtitle = addr + " · " + t("仅查看")
			actions = append(actions, launcherAction{result: r})
			return
		}
		r.Confirmation = fmt.Sprintf(t("确认%s %s？未保存的更改可能丢失。"), label, name)
		actions = append(actions, launcherAction{r, func() error {
			if port != 0 {
				if l.deps.TerminatePortProcess == nil {
					return errors.ErrUnsupported
				}
				return l.deps.TerminatePortProcess(context.Background(), p.PID, p.Identity, port)
			}
			if l.deps.TerminateProcess == nil {
				return errors.ErrUnsupported
			}
			return l.deps.TerminateProcess(p.PID, p.Identity, force)
		}})
	}
	for _, p := range processes {
		if port != 0 {
			if c, ok := listeners[p.PID]; ok {
				p.Identity = c.ProcessIdentity
				add(p, c.Local)
				delete(listeners, p.PID)
			}
		} else if (pidErr == nil && pid == p.PID) || (pidErr != nil && strings.Contains(strings.ToLower(p.Name), arg)) {
			add(p, p.Path)
		}
	}
	for _, c := range listeners {
		add(metrics.Process{PID: c.PID, Name: c.Process}, c.Local)
	}
	slices.SortStableFunc(actions, func(a, b launcherAction) int {
		return cmp.Or(cmp.Compare(len(a.result.Title), len(b.result.Title)), strings.Compare(a.result.Title, b.result.Title))
	})
	return actions
}

func deviceNameRank(query, name string) int {
	q := strings.ToLower(strings.TrimSpace(query))
	name = strings.ToLower(name)
	if q == name {
		return 2
	}
	if utf8.RuneCountInString(q) >= 3 && slices.Contains(strings.Fields(name), q) {
		return 1
	}
	return 0
}
