//go:build !windows

package main

import "errors"

type quitControl struct{}

func listenQuitControl() (*quitControl, error) {
	return nil, errors.New("quit-control: unsupported platform")
}
func (q *quitControl) wait()  {}
func (q *quitControl) close() {}
func requestQuit() error      { return errors.New("quit-control: unsupported platform") }
