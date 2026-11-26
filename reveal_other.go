//go:build !windows

package main

import "errors"

func revealFile(string) error { return errors.New("当前系统不支持打开所在文件夹") }
