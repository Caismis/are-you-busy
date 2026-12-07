// 通知状态的读取辅助，供 mcp-revoke-verify 使用。
package main

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// notificationSummary 汇总通知列表，用于验证撤销凭证没有取消已受理的提醒。
type notificationSummary struct {
	count      int
	cancelled  int
	firstTitle string
	firstState string
}

// notificationsDetail 用设备凭证读取通知列表（设备凭证不受 Agent 凭证撤销影响）。
func notificationsDetail(base, deviceToken string) (notificationSummary, error) {
	var out notificationSummary
	req, err := http.NewRequest(http.MethodGet, base+"/api/v1/notifications?limit=100", nil)
	if err != nil {
		return out, err
	}
	req.Header.Set("Authorization", "Bearer "+deviceToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()

	var body struct {
		Notifications []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
			State string `json:"state"`
		} `json:"notifications"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return out, fmt.Errorf("decode notifications: %w", err)
	}
	out.count = len(body.Notifications)
	for i, n := range body.Notifications {
		if n.State == "cancelled" {
			out.cancelled++
		}
		if i == 0 {
			out.firstTitle = n.Title
			out.firstState = n.State
		}
	}
	return out, nil
}
