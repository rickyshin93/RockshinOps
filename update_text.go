package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
)

type updateStrings struct {
	MenuItem           string
	Checking           string
	Cancel             string
	OK                 string
	UpToDate           string
	Unavailable        string
	Error              string
	Install            string
	RemindLater        string
	Skip               string
	AutomaticDownloads string
	ReleaseNotes       string
	Downloading        string
	Installing         string
	Ready              string
	Later              string
	Relaunch           string
}

var updateLocale = mygo.App.Locale

func updateText() updateStrings {
	locale := strings.ToLower(updateLocale())
	if strings.HasPrefix(locale, "zh") {
		if strings.Contains(locale, "hant") || strings.Contains(locale, "tw") || strings.Contains(locale, "hk") || strings.Contains(locale, "mo") {
			return updateStrings{
				MenuItem: "檢查更新項目…", Checking: "正在檢查更新項目…", Cancel: "取消", OK: "好",
				UpToDate: "已是最新版本！", Unavailable: "無法更新", Error: "更新發生錯誤！",
				Install: "安裝更新項目", RemindLater: "稍後提醒我", Skip: "略過此版本",
				AutomaticDownloads: "日後自動下載並安裝更新項目", ReleaseNotes: "版本說明：",
				Downloading: "正在下載更新項目…", Installing: "正在安裝更新項目…",
				Ready: "準備重新啟動", Later: "稍後", Relaunch: "立即重新啟動",
			}
		}
		return updateStrings{
			MenuItem: "检查更新…", Checking: "正在检查更新…", Cancel: "取消", OK: "好",
			UpToDate: "已是最新版本！", Unavailable: "无法更新", Error: "更新出错！",
			Install: "安装更新", RemindLater: "稍后提醒我", Skip: "跳过这个版本",
			AutomaticDownloads: "以后自动下载并安装更新", ReleaseNotes: "更新说明：",
			Downloading: "正在下载更新…", Installing: "正在安装更新…",
			Ready: "可以重新启动了", Later: "稍后", Relaunch: "立即重新启动",
		}
	}
	return updateStrings{
		MenuItem: "Check for Updates…", Checking: "Checking for updates…", Cancel: "Cancel", OK: "OK",
		UpToDate: "You’re up to date!", Unavailable: "Updates Unavailable", Error: "Update Error!",
		Install: "Install Update", RemindLater: "Remind Me Later", Skip: "Skip This Version",
		AutomaticDownloads: "Automatically download and install updates in the future", ReleaseNotes: "Release Notes:",
		Downloading: "Downloading update…", Installing: "Installing update…",
		Ready: "Ready to Relaunch", Later: "Later", Relaunch: "Relaunch Now",
	}
}

func (t updateStrings) availableTitle(app string) string {
	if strings.HasPrefix(strings.ToLower(updateLocale()), "zh") {
		return fmt.Sprintf("%s 有新版本可用！", app)
	}
	return fmt.Sprintf("A new version of %s is available!", app)
}

func (t updateStrings) availableDetail(app, version, current string) string {
	if strings.HasPrefix(strings.ToLower(updateLocale()), "zh") {
		return fmt.Sprintf("%s %s 现已推出，你当前的版本是 %s。要现在安装吗？", app, version, current)
	}
	return fmt.Sprintf("%s %s is now available—you have %s. Would you like to install it now?", app, version, current)
}

func (t updateStrings) upToDateDetail(app, version string) string {
	if strings.HasPrefix(strings.ToLower(updateLocale()), "zh") {
		return fmt.Sprintf("%s %s 是目前可用的最新版本。", app, version)
	}
	return fmt.Sprintf("%s %s is currently the newest version available.", app, version)
}

func (t updateStrings) unavailableDetail(app string) string {
	if strings.HasPrefix(strings.ToLower(updateLocale()), "zh") {
		return fmt.Sprintf("%s 无法在当前安装位置自行更新。如果它是通过软件包管理器安装的，请在那里更新。", app)
	}
	return fmt.Sprintf("%s cannot update itself where it is installed. If a package manager installed it, update it there.", app)
}

func (t updateStrings) checkErrorDetail(err error) string {
	if strings.HasPrefix(strings.ToLower(updateLocale()), "zh") {
		return fmt.Sprintf("检查更新时出错，请稍后再试。\n\n%s", err)
	}
	return fmt.Sprintf("An error occurred while checking for updates. Please try again later.\n\n%s", err)
}

func (t updateStrings) installErrorDetail(err error) string {
	if strings.HasPrefix(strings.ToLower(updateLocale()), "zh") {
		return fmt.Sprintf("安装更新时出错，请稍后再试。\n\n%s", err)
	}
	return fmt.Sprintf("An error occurred while installing the update. Please try again later.\n\n%s", err)
}

func (t updateStrings) readyDetail(app, version string) string {
	if strings.HasPrefix(strings.ToLower(updateLocale()), "zh") {
		return fmt.Sprintf("%s %s 已安装，将在下次打开 %s 时启动。立即重新启动即可开始使用。", app, version, app)
	}
	return fmt.Sprintf("%s %s is installed and starts the next time you open %s. Relaunch now to start using it.", app, version, app)
}

func (t updateStrings) progress(downloaded, total string) string {
	if strings.HasPrefix(strings.ToLower(updateLocale()), "zh") {
		return downloaded + " / " + total
	}
	return downloaded + " of " + total
}
