// 端口选择与网关生命周期辅助。
package main

import (
	"fmt"
	"net"
)

// freeAddr 让操作系统分配一个空闲端口，避免固定端口与残留进程或并行测试冲突。
func freeAddr() (string, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("listen on ephemeral port: %w", err)
	}
	defer l.Close()
	return l.Addr().String(), nil
}
