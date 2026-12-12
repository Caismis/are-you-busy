//go:build !unix

package fileperm

// Windows 不使用 POSIX umask；文件访问由 ACL 控制。
func RestrictProcessUmask() {}
