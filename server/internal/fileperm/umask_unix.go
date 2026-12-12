//go:build unix

package fileperm

import "syscall"

// SQLite 会在运行中按进程 umask 创建/重建 WAL 和 SHM 文件；只靠启动后 chmod
// 不能覆盖将来重建出来的文件。server 处理通知正文与前台应用数据，本进程创建
// 的文件默认都不该给同机其他用户读。
func RestrictProcessUmask() {
	syscall.Umask(0o077)
}
