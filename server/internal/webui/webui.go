// Package webui 提供一个单页 Web 界面，用来观察和调试 attention-gateway。
//
// 它是 server 的只读观察面 + 少量运维操作（发测试通知、开关专注、取消通知），
// 复用 /api/v1/* 的同一套 HTTP 接口，因此页面看到的和 Agent 通过 MCP 看到的是同一份状态。
//
// 静态资源用 embed 打进二进制，不引入任何前端构建步骤。
// 页面本身不需要 token（浏览器直接加载），但它发起的 API 调用需要 bearer token，
// 由前端存在 localStorage 里、首次访问时提示输入。
package webui

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed assets
var assetsFS embed.FS

// Handler 返回挂载在 /ui/ 下的静态文件处理器。
//
// 页面在 /ui/ 下，引用相对路径 style.css 和 app.js；
// 前端请求 API 时使用绝对路径 /api/v1/...，所以部署时不要把 /ui 放在反向代理的子路径后面，
// 否则页面能加载但 API 会 404。
func Handler() http.Handler {
	sub, err := fs.Sub(assetsFS, "assets")
	if err != nil {
		// 嵌入在编译期固定，这里出错说明 assets 目录被删了，属于构建问题。
		panic("webui: embedded assets missing: " + err.Error())
	}
	return http.StripPrefix("/ui/", http.FileServer(http.FS(sub)))
}
