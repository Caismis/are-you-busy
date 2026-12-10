package mcp

import (
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// registerTools 注册 12 个固定名字的 MCP 工具。
//
// 工具名是跨 Bot 契约的一部分，不能改。描述里写清楚「什么时候用、参数什么含义、
// 返回什么、有什么副作用」，目标是 Agent 只看工具描述就能正确使用。
func (s *Server) registerTools() {
	sdkmcp.AddTool(s.sdk, &sdkmcp.Tool{
		Name:  "get_user_status",
		Title: "Get user status",
		Description: `Report how interruptible the user is right now. Call this before notifying the user.
The server returns objective state only: state, interruptibility (0.0 = do not disturb,
1.0 = interrupt freely), confidence (0.0-1.0), validUntil, estimatedFreeAt, reasons, and
whether the state was inferred or explicitly set. The server never decides whether you
should notify; that decision is yours. If validUntil has passed, call this again.
Takes no parameters.`,
		InputSchema:  getUserStatusInputSchema(),
		OutputSchema: userStatusOutputSchema(),
		Annotations:  toolAnnotations("Get user status", true, false, true, false),
	}, s.getUserStatus)

	sdkmcp.AddTool(s.sdk, &sdkmcp.Tool{
		Name:  "set_user_state",
		Title: "Set explicit user state",
		Description: `Explicitly override the user's state, for example while the user says they are in a
meeting, sleeping, or focusing. The override wins over inferred device signals until its
"until" deadline passes or clear_user_state is called. Returns the re-evaluated status.
Set interruptibility yourself (0.0-1.0) when you know it; omit it to use a conservative
default for the chosen state. Use this only when you have a real reason (user told you,
calendar, etc.); otherwise prefer get_user_status and let the server infer.`,
		InputSchema:  setUserStateInputSchema(),
		OutputSchema: userStatusOutputSchema(),
		Annotations:  toolAnnotations("Set explicit user state", false, false, true, false),
	}, s.setUserState)

	sdkmcp.AddTool(s.sdk, &sdkmcp.Tool{
		Name:  "clear_user_state",
		Title: "Clear explicit user state",
		Description: `Remove any explicit state override and return the status re-evaluated from device signals.
Idempotent: succeeds even when no override exists. Use it when the reason for the override
is gone (meeting ended, user woke up, focus session over).`,
		InputSchema:  clearUserStateInputSchema(),
		OutputSchema: clearUserStateOutputSchema(),
		Annotations:  toolAnnotations("Clear explicit user state", false, true, true, false),
	}, s.clearUserState)

	sdkmcp.AddTool(s.sdk, &sdkmcp.Tool{
		Name:  "send_notification",
		Title: "Send notification",
		Description: `Queue a notification for the user. The server persists it and delivers it according to
deliveryPolicy, priority, deliverAfter, expiresAt, and the user's actual state. It does not
interpret the content or run an LLM, so write a self-contained title and body.

Priority: use "urgent" only when the user must act for you to continue (approval) or for a
real failure; it may interrupt deep focus. Use "normal" for ordinary task completion and
"low" for information that can wait.
deliveryPolicy: "immediate" delivers as soon as possible, "next_breakpoint" waits for a
natural pause (good default for task completion); low-priority items have a bounded fallback
that still respects meeting, focus, absence, and sleep. "batch" holds non-urgent notifications
for later batch delivery; it does not merge their content. An urgent priority overrides the
waiting semantics of next_breakpoint/batch once deliverAfter permits delivery; sleep still hard-blocks it.
deliverAfter is an earliest time, not a guarantee. expiresAt is the deadline for completing
delivery: if it passes while the notification is still queued or scheduled (including after
lease recovery requeues it), the server marks it expired; an actively delivered notification
is not expired by expiresAt alone. Returns the notification with its id and initial state; use
get_notification or list_notifications to track delivery.`,
		InputSchema:  sendNotificationInputSchema(),
		OutputSchema: notificationOutputSchema(),
		Annotations:  toolAnnotations("Send notification", false, false, false, false),
	}, s.sendNotification)

	sdkmcp.AddTool(s.sdk, &sdkmcp.Tool{
		Name:  "get_notification",
		Title: "Get notification",
		Description: `Fetch one notification by id, including its current state, priority, delivery policy, and
timestamps (scheduledFor, deliveredAt, deliveryConfirmedAt, readAt, dismissedAt, expiresAt). Use
list_notifications when you do not know the id.`,
		InputSchema:  getNotificationInputSchema(),
		OutputSchema: notificationOutputSchema(),
		Annotations:  toolAnnotations("Get notification", true, false, true, false),
	}, s.getNotification)

	sdkmcp.AddTool(s.sdk, &sdkmcp.Tool{
		Name:  "list_notifications",
		Title: "List notifications",
		Description: `List notifications, newest first within the returned candidate window, optionally
filtered by state, sourceAgent, priority, and createdAt >= since. The backend applies
state/sourceAgent/priority in the store, reads up to 500 candidates in store order (higher
priority first, then oldest createdAt), and only then applies since/limit, so matches outside
that window can be omitted. Use it to find notification ids, check what is still queued, or
review what was delivered. limit defaults to 20 and is capped at 100. States: queued,
scheduled, delivered, read, dismissed, expired, cancelled.`,
		InputSchema:  listNotificationsInputSchema(),
		OutputSchema: notificationListOutputSchema(),
		Annotations:  toolAnnotations("List notifications", true, false, true, false),
	}, s.listNotifications)

	sdkmcp.AddTool(s.sdk, &sdkmcp.Tool{
		Name:  "update_notification",
		Title: "Update notification",
		Description: `Change the content or scheduling of a notification that is still queued or scheduled
and has not been claimed by any device. Only the fields you provide change; omit everything
you do not want to touch. At least one field besides id is required. Once a device has claimed
a notification it cannot be edited, even if lease recovery requeues it; cancel it and create a
replacement instead. Use cancel_notification to stop delivery entirely.`,
		InputSchema:  updateNotificationInputSchema(),
		OutputSchema: notificationOutputSchema(),
		Annotations:  toolAnnotations("Update notification", false, true, true, false),
	}, s.updateNotification)

	sdkmcp.AddTool(s.sdk, &sdkmcp.Tool{
		Name:  "cancel_notification",
		Title: "Cancel notification",
		Description: `Cancel a queued or scheduled notification so it will not be delivered. Already cancelled
notifications are returned unchanged (idempotent). Delivered, read, dismissed, and expired
notifications cannot be cancelled; inspect them with get_notification instead. The optional
reason is accepted for forward compatibility but is not persisted.`,
		InputSchema:  cancelNotificationInputSchema(),
		OutputSchema: notificationOutputSchema(),
		Annotations:  toolAnnotations("Cancel notification", false, true, true, false),
	}, s.cancelNotification)

	sdkmcp.AddTool(s.sdk, &sdkmcp.Tool{
		Name:  "list_agents",
		Title: "List agents",
		Description: `List registered agent identities with their ids, platforms, descriptions, and capability
tags. Use the returned agentId values as send_message recipients. get_inbox has no agent id
parameter: it always reads the inbox bound to your own credential. Takes no parameters.`,
		InputSchema:  listAgentsInputSchema(),
		OutputSchema: agentListOutputSchema(),
		Annotations:  toolAnnotations("List agents", true, false, true, true),
	}, s.listAgents)

	sdkmcp.AddTool(s.sdk, &sdkmcp.Tool{
		Name:  "send_message",
		Title: "Send agent message",
		Description: `Send a message to another agent's mailbox. The message is always persisted first and
stays unread in the inbox until the recipient acknowledges it with ack_message; get_inbox only
reads it and does not mark it read. Depending on server deployment, MCP
Events wake-up may be wired as a best-effort extra, but it is never guaranteed; recipients
must still poll. The server never guarantees that the other agent starts working immediately,
and never runs the other agent itself. The sender is always the agent bound to your credential;
do not pass agentId unless it equals your own id. Cannot send to yourself.`,
		InputSchema:  sendMessageInputSchema(),
		OutputSchema: messageOutputSchema(),
		Annotations:  toolAnnotations("Send agent message", false, false, false, true),
	}, s.sendMessage)

	sdkmcp.AddTool(s.sdk, &sdkmcp.Tool{
		Name:  "get_inbox",
		Title: "Get inbox",
		Description: `Read your mailbox, newest first. unreadOnly defaults to true; set it to false to include
already-read messages. Reading does not mark messages as read: call ack_message after you
have handled one, otherwise unreadCount stays high. limit defaults to 20 and is capped at
100. The inbox is always your own: the agent is determined by your credential and there is
no parameter to read another agent's inbox.`,
		InputSchema:  getInboxInputSchema(),
		OutputSchema: inboxOutputSchema(),
		Annotations:  toolAnnotations("Get inbox", true, false, true, true),
	}, s.getInbox)

	sdkmcp.AddTool(s.sdk, &sdkmcp.Tool{
		Name:  "ack_message",
		Title: "Acknowledge message",
		Description: `Mark a mailbox message as read/acknowledged. Idempotent: acknowledging an already-read
message succeeds. Only the recipient can acknowledge; messages addressed to another agent are
rejected. The recipient identity comes from your credential. Call this after you have
actually handled the message so unreadCount stays meaningful.`,
		InputSchema:  ackMessageInputSchema(),
		OutputSchema: messageOutputSchema(),
		Annotations:  toolAnnotations("Acknowledge message", false, true, true, true),
	}, s.ackMessage)
}
