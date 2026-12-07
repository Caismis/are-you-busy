//go:build windows

package sensor

import (
	"encoding/binary"
	"errors"
	"fmt"

	"golang.org/x/sys/windows/registry"
)

// win32MediaSensor 通过注册表 CapabilityAccessManager\ConsentStore 判断
// 麦克风 / 摄像头是否正在被使用。
//
// 原理：Windows 10 1809+ 在每次应用访问麦克风/摄像头时写入
// LastUsedTimeStart / LastUsedTimeStop（FILETIME，REG_QWORD）。
// 对一个应用而言，Start > Stop（或 Stop 为 0）即表示「正在使用」。
//
// 局限（在 README 里也会写）：
//   - 只覆盖走了系统隐私授权层的应用；少数驱动直连设备的情况看不到；
//   - 服务/系统级别的占用不一定写在 HKCU 下。
//
// 作为「是否在开会」的辅助信号足够，不作为唯一依据。
type win32MediaSensor struct{}

const (
	consentStoreMicrophone = `Software\Microsoft\Windows\CurrentVersion\CapabilityAccessManager\ConsentStore\microphone`
	consentStoreWebcam     = `Software\Microsoft\Windows\CurrentVersion\CapabilityAccessManager\ConsentStore\webcam`

	lastUsedTimeStart = "LastUsedTimeStart"
	lastUsedTimeStop  = "LastUsedTimeStop"
)

func (win32MediaSensor) InUse() (MediaUsage, error) {
	mic, micErr := consentStoreInUse(consentStoreMicrophone)
	cam, camErr := consentStoreInUse(consentStoreWebcam)
	return MediaUsage{Mic: mic, Camera: cam}, errors.Join(micErr, camErr)
}

// consentStoreInUse 遍历某个 ConsentStore 键下的应用子键。
// 结构：ConsentStore\<类别>\<包名>\... 以及 ConsentStore\<类别>\NonPackaged\<转义后的路径>。
func consentStoreInUse(rel string) (bool, error) {
	return walkConsentKey(rel, 0)
}

func walkConsentKey(rel string, depth int) (bool, error) {
	const maxDepth = 2
	key, err := registry.OpenKey(registry.CURRENT_USER, rel, registry.READ)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("sensor: open %s: %w", rel, err)
	}
	defer key.Close()

	if depth > 0 && keyInUse(key) {
		return true, nil
	}
	if depth >= maxDepth {
		return false, nil
	}
	names, err := key.ReadSubKeyNames(-1)
	if err != nil {
		return false, fmt.Errorf("sensor: list %s: %w", rel, err)
	}
	for _, name := range names {
		child := rel + `\` + name
		inUse, err := walkConsentKey(child, depth+1)
		if err != nil {
			// 单个子键读不了（权限/并发删除）不应让整个信号失败。
			continue
		}
		if inUse {
			return true, nil
		}
	}
	return false, nil
}

// keyInUse 判断单个应用的 Start/Stop 时间戳是否表示「正在使用」。
func keyInUse(key registry.Key) bool {
	start, okStart := readTimestamp(key, lastUsedTimeStart)
	stop, okStop := readTimestamp(key, lastUsedTimeStop)
	if !okStart || start == 0 {
		return false
	}
	if !okStop || stop == 0 {
		return true
	}
	return start > stop
}

// readTimestamp 读取 FILETIME 数值。个别系统版本把值写成 REG_BINARY，
// 因此 QWORD 读不到时再按 8 字节小端解析一次。
func readTimestamp(key registry.Key, name string) (uint64, bool) {
	if v, _, err := key.GetIntegerValue(name); err == nil {
		return v, true
	}
	raw, _, err := key.GetBinaryValue(name)
	if err != nil || len(raw) < 8 {
		return 0, false
	}
	return binary.LittleEndian.Uint64(raw[:8]), true
}
