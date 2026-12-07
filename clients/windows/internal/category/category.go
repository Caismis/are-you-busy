// Package category 把 Windows 进程名粗略映射成通知/状态用的应用分类。
//
// 只做粗分类（work / communication / entertainment / other），精细判断由 server 融合。
// 映射表按进程名（不含路径、不区分大小写）匹配，命中优先级从高到低。
package category

import (
	"path/filepath"
	"strings"
)

// 分类取值，与 ARCHITECTURE.md 的 foregroundCategory 一致。
const (
	Work          = "work"
	Communication = "communication"
	Entertainment = "entertainment"
	Other         = "other"
)

// 进程名映射表。进程名写小写、带 .exe；匹配前会先统一处理。
//
// 说明：这里只列常见应用，未命中的一律 other——宁可不分类也不要误判成「工作」，
// 因为误判成 work 会让 server 低估打断成本。
var table = map[string]string{
	// ---- 开发 / 办公 ----
	"code.exe":              Work,
	"code - insiders.exe":   Work,
	"cursor.exe":            Work,
	"devenv.exe":            Work,
	"idea64.exe":            Work,
	"goland64.exe":          Work,
	"pycharm64.exe":         Work,
	"webstorm64.exe":        Work,
	"clion64.exe":           Work,
	"rider64.exe":           Work,
	"datagrip64.exe":        Work,
	"androidstudio64.exe":   Work,
	"eclipse.exe":           Work,
	"sublime_text.exe":      Work,
	"notepad++.exe":         Work,
	"notepad.exe":           Work,
	"vim.exe":               Work,
	"nvim.exe":              Work,
	"emacs.exe":             Work,
	"windowsterminal.exe":   Work,
	"wt.exe":                Work,
	"conhost.exe":           Work,
	"powershell.exe":        Work,
	"pwsh.exe":              Work,
	"cmd.exe":               Work,
	"windowspowershell.exe": Work,
	"mintty.exe":            Work,
	"git-bash.exe":          Work,
	"winword.exe":           Work,
	"excel.exe":             Work,
	"powerpnt.exe":          Work,
	"outlook.exe":           Communication,
	"onenote.exe":           Work,
	"wps.exe":               Work,
	"et.exe":                Work,
	"wpp.exe":               Work,
	"acrobat.exe":           Work,
	"acrord32.exe":          Work,
	"foxitpdfreader.exe":    Work,
	"sumatrapdf.exe":        Work,
	"obsidian.exe":          Work,
	"typora.exe":            Work,
	"notion.exe":            Work,
	"xmind.exe":             Work,
	"everything.exe":        Work,
	"explorer.exe":          Work,
	"taskmgr.exe":           Work,
	"mstsc.exe":             Work,
	"vmware.exe":            Work,
	"virtualbox.exe":        Work,
	"docker desktop.exe":    Work,
	"postman.exe":           Work,
	"insomnia.exe":          Work,
	"ssms.exe":              Work,
	"navicat.exe":           Work,
	"dbeaver.exe":           Work,
	"redisinsight.exe":      Work,
	"fiddler.exe":           Work,
	"wireshark.exe":         Work,
	"processhacker.exe":     Work,
	"procexp64.exe":         Work,

	// ---- 沟通 / 会议 ----
	"wechat.exe":         Communication,
	"weixin.exe":         Communication,
	"wechatapp.exe":      Communication,
	"wxwork.exe":         Communication,
	"wework.exe":         Communication,
	"qq.exe":             Communication,
	"tim.exe":            Communication,
	"dingtalk.exe":       Communication,
	"feishu.exe":         Communication,
	"lark.exe":           Communication,
	"teams.exe":          Communication,
	"ms-teams.exe":       Communication,
	"zoom.exe":           Communication,
	"wemeetapp.exe":      Communication,
	"tencentmeeting.exe": Communication,
	"voov.exe":           Communication,
	"skype.exe":          Communication,
	"slack.exe":          Communication,
	"discord.exe":        Communication,
	"telegram.exe":       Communication,
	"whatsapp.exe":       Communication,
	"thunderbird.exe":    Communication,
	"mailmaster.exe":     Communication,

	// ---- 娱乐 ----
	"steam.exe":             Entertainment,
	"steamwebhelper.exe":    Entertainment,
	"epicgameslauncher.exe": Entertainment,
	"battle.net.exe":        Entertainment,
	"wegame.exe":            Entertainment,
	"spotify.exe":           Entertainment,
	"cloudmusic.exe":        Entertainment,
	"qqmusic.exe":           Entertainment,
	"kugou.exe":             Entertainment,
	"potplayermini64.exe":   Entertainment,
	"potplayermini.exe":     Entertainment,
	"vlc.exe":               Entertainment,
	"mpv.exe":               Entertainment,
	"mpc-hc64.exe":          Entertainment,
	"bilibili.exe":          Entertainment,
	"哔哩哔哩.exe":              Entertainment,
	"iqiyi.exe":             Entertainment,
	"youku.exe":             Entertainment,
	"tencentvideo.exe":      Entertainment,
	"netflix.exe":           Entertainment,
	"twitch.exe":            Entertainment,
	"obs64.exe":             Entertainment,
	"obs32.exe":             Entertainment,
}

// Of 返回进程名对应的粗分类。
//
// 入参可以是完整路径（如 C:\...\Code.exe）或裸进程名；大小写不敏感。
// 空字符串、无法识别的进程名返回 Other。
func Of(processName string) string {
	name := normalize(processName)
	if name == "" {
		return Other
	}
	if c, ok := table[name]; ok {
		return c
	}
	return Other
}

// normalize 去掉路径、统一小写，并补全 .exe 后缀。
func normalize(processName string) string {
	name := strings.TrimSpace(processName)
	if name == "" {
		return ""
	}
	// Windows 路径分隔符；同时兼容调用方传入的 Unix 风格路径（测试/日志里常见）。
	if i := strings.LastIndexAny(name, `\/`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.ToLower(name)
	if name == "" {
		return ""
	}
	// 有些 API 返回不带扩展名的名字，补上以便统一查表。
	if filepath.Ext(name) == "" {
		name += ".exe"
	}
	return name
}
