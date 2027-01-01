package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

const devicePeerTaskEvents = "peer_task_events"
const devicePeerEventCap = 256
const devicePeerEventBatch = 60
const devicePeerEventBytes = 65536
const devicePeerEventWaitMS = 15000

type deviceEventQueue struct {
	mu              sync.Mutex
	source, epoch   string
	cursor, dropped uint64
	rows            []object
	wake            chan struct{}
}

var peerEvents deviceEventQueue

func (queue *deviceEventQueue) selectSource(source string) {
	if queue.epoch == "" {
		queue.epoch = id()
		queue.wake = make(chan struct{})
	}
	if queue.source != source {
		queue.source = source
		queue.cursor, queue.dropped = 0, 0
		queue.rows = nil
	}
}

func (queue *deviceEventQueue) publish(source string, event any) {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	queue.selectSource(source)
	queue.cursor++
	if len(wire(event)) > devicePeerEventBytes {
		queue.rows = nil
		queue.dropped = queue.cursor
	} else {
		if len(queue.rows) == devicePeerEventCap {
			queue.dropped = uintOr(queue.rows[0]["cursor"], 0)
			queue.rows = queue.rows[1:]
		}
		queue.rows = append(queue.rows, object{"cursor": queue.cursor, "event": event})
	}
	close(queue.wake)
	queue.wake = make(chan struct{})
}

func (queue *deviceEventQueue) read(ctx context.Context, source string, args object) (object, error) {
	cursor, hasCursor := uintValue(args["cursor"])
	epoch, hasEpoch := args["epoch"].(string)
	wait, hasWait := uintValue(args["waitMs"])
	_, waitPresent := args["waitMs"]
	if args["cursor"] != nil && !hasCursor || args["epoch"] != nil && !hasEpoch ||
		waitPresent && !hasWait || wait > devicePeerEventWaitMS {
		return nil, errors.New("INVALID_ARGUMENT: peer_task_events expects cursor:uint|null, epoch:string and waitMs <= 15000")
	}
	timer := time.NewTimer(time.Duration(wait) * time.Millisecond)
	defer timer.Stop()
	for {
		queue.mu.Lock()
		queue.selectSource(source)
		wake := queue.wake
		gap := hasCursor && (cursor < queue.dropped || cursor > queue.cursor || epoch != queue.epoch)
		rows := []object{}
		next := queue.cursor
		if hasCursor && !gap {
			for _, row := range queue.rows {
				if current := uintOr(row["cursor"], 0); current > cursor {
					next = current
					rows = append(rows, row)
					if len(rows) == devicePeerEventBatch {
						break
					}
				}
			}
		}
		result := object{"epoch": queue.epoch, "cursor": next, "gap": gap, "events": rows}
		queue.mu.Unlock()
		if gap || !hasCursor || len(rows) != 0 || wait == 0 {
			return result, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
			return result, nil
		case <-wake:
		}
	}
}

func deviceDispatchOp(op string) bool {
	switch op {
	case "codex_create", "codex_send", "codex_resume", "agent_create", "agent_send":
		return true
	default:
		return false
	}
}

func deviceBindingArguments(ctx context.Context, origin object, op string, args object) (any, error) {
	if !deviceDispatchOp(op) {
		return nil, nil
	}
	if notify, exists := args["notify"]; exists {
		schema := obj(field(field(operation(op), "inputSchema"), "properties"))["notify"]
		if obj(schema) == nil {
			return nil, fmt.Errorf("INVALID_ARGUMENT: %s does not accept notify; query guide for this op.", op)
		}
		if invalid := checkSchema("device-notify", op, "notify", schema, notify); invalid != nil {
			return nil, errors.New(wire(invalid))
		}
	}
	args = clone(args)
	if err := normalizeNotification(args); err != nil {
		return nil, err
	}
	binding := object{
		"agent":                args["agent"],
		"title":                dispatchTitle(args),
		"purpose":              args["purpose"],
		"previousTurnId":       args["turnId"],
		"localContextCaptured": true,
	}
	if targetTask := str(dispatchFirstString(args["threadId"], args["taskId"])); targetTask != "" {
		binding["taskId"] = targetTask
	}
	if notify, exists := args["notify"]; exists {
		binding["notify"] = notify
	}
	if ingress := text(origin, "ingressId"); ingress != "" {
		binding["ingressId"] = ingress
	}
	if caller := validatedDispatchCaller(ctx.Value(&localControlCallerKey)); caller != nil {
		binding["caller"] = caller
	}
	if daemon := localAntigravityDaemon(ctx); daemon != nil {
		if data := daemon.object(); data != nil {
			binding["localDaemon"] = data
		}
	}
	if localAntigravityAmbiguous(ctx) {
		binding["localDaemonAmbiguous"] = true
	}
	return binding, nil
}

func (c *deviceController) bindForwardResult(ctx context.Context, m *deviceMember, request string, value any) error {
	c.recordsMu.Lock()
	row := c.records.forward(request)
	var ticket deviceForwardRecord
	if row != nil {
		ticket = *row
	}
	c.recordsMu.Unlock()
	if ticket.DeviceID != m.peer.DeviceID || ticket.Notification == nil {
		return nil
	}
	result := clone(obj(value))
	if result == nil {
		return nil
	}
	result["requestId"] = request
	bound, err := bindNotificationDevice(ctx, ticket.DeviceID, m.peer.Name, ticket.SourceID, ticket.Op, ticket.SentAt, ticket.Order, obj(ticket.Notification), result)
	if err != nil || !bound {
		return err
	}
	return c.changeRecords(func(records *deviceRecords) {
		if row := records.forward(request); row != nil && row.DeviceID == ticket.DeviceID {
			row.Notification = nil
		}
	})
}

func (c *deviceController) peerEventRequest(ctx context.Context, m *deviceMember, op string, args object) (any, error) {
	return c.peerControlRequest(ctx, m, "query", op, args)
}

func (c *deviceController) peerControlCall(ctx context.Context, m *deviceMember, tool, op string, args object) (any, bool, error) {
	m.mu.RLock()
	online, path := m.status.online, m.status.path
	m.mu.RUnlock()
	if !online {
		return nil, false, deviceOffline()
	}
	select {
	case m.slots <- struct{}{}:
		defer func() { <-m.slots }()
	default:
		return nil, false, errors.New("DEVICE_BUSY: Member request capacity reached; wait for an active request.")
	}
	wait, cancel := context.WithTimeout(ctx, 23*time.Second)
	defer cancel()
	prepared, err := c.prepare(wait, m, path)
	if err != nil {
		return nil, false, err
	}
	payload := object{"version": deviceProtocolVersion, "tool": tool, "body": object{"op": op, "args": args}, "origin": object{}}
	response, err := prepared.send(wait, payload, 23*time.Second)
	if err != nil {
		return nil, false, err
	}
	value, err := egressToolValue(response)
	if err != nil {
		return nil, false, err
	}
	return value, field(response, "isError") == true, nil
}

func (c *deviceController) peerControlRequest(ctx context.Context, m *deviceMember, tool, op string, args object) (any, error) {
	value, isError, err := c.peerControlCall(ctx, m, tool, op, args)
	if err != nil {
		return nil, err
	}
	if isError {
		return nil, errors.New(wire(value))
	}
	return value, nil
}

func deviceForwardUnconfirmed(value object) bool {
	if value == nil {
		return true
	}
	if text(value, "state") == "unconfirmed" {
		return true
	}
	code := field(value["error"], "code")
	return code == "OPERATION_UNCONFIRMED" || code == "SUBMISSION_UNCONFIRMED"
}

func deviceForwardTerminalFailureState(state string) bool {
	return slices.Contains([]string{"failed", "rejected", "cancelled", "not-executed", "rolled-back"}, state)
}

func deviceForwardTerminalNoTurn(value object) bool {
	if value == nil {
		return false
	}
	if _, turn := notificationDeviceIdentity(value, 0); turn != "" {
		return false
	}
	state := text(value, "state")
	if deviceForwardTerminalFailureState(state) {
		return true
	}
	if state != "completed" {
		return false
	}
	if text(value, "dispatchMode") == "queued" || str(dispatchFirstString(value["queueId"], field(value["result"], "queueId"))) != "" {
		return false
	}
	return true
}

func (c *deviceController) resolvePeerEventForwardRequest(device, requestID, queueID string) string {
	c.recordsMu.Lock()
	defer c.recordsMu.Unlock()
	if requestID != "" {
		if row := c.records.forward(requestID); row != nil && row.DeviceID == device {
			return requestID
		}
	}
	if queueID != "" {
		if row := c.records.forward(queueID); row != nil && row.DeviceID == device {
			return queueID
		}
	}
	return requestID
}

func (c *deviceController) resolveNotificationDeviceSource(device, task, turn string) (string, bool, error) {
	owner, reqID, found, err := notificationDeviceBindingOwnership(device, task, turn)
	if err != nil || !found || owner == "" {
		return "", false, err
	}
	c.recordsMu.Lock()
	defer c.recordsMu.Unlock()
	if !c.records.hasTask(device, task) {
		return "", false, nil
	}
	if reqID != "" {
		if row := c.records.forward(reqID); row != nil {
			if row.DeviceID == device && row.SourceID == owner {
				return owner, true, nil
			}
			return "", false, nil
		}
	}
	if c.records.hasTaskSource(device, task, owner) {
		return owner, true, nil
	}
	return "", false, nil
}

func (c *deviceController) pendingPeerEventRequests(device string, event object) []string {
	candidates := make([]string, 0, 4)
	addCandidate := func(reqID, queueID string) {
		if resolved := c.resolvePeerEventForwardRequest(device, reqID, queueID); resolved != "" {
			candidates = append(candidates, resolved)
		}
	}
	causedBy := obj(event["causedBy"])
	addCandidate(text(causedBy, "requestId"), text(causedBy, "queueId"))
	addCandidate(text(causedBy, "lastRequestId"), text(causedBy, "lastQueueId"))
	for _, raw := range arr(event["dispatches"]) {
		row := obj(raw)
		addCandidate(text(row, "requestId"), text(row, "queueId"))
	}
	if len(candidates) == 0 {
		return nil
	}
	type orderedForward struct {
		requestID string
		order     uint64
		index     int
	}
	c.recordsMu.Lock()
	seen := map[string]bool{}
	matched := make([]orderedForward, 0, len(candidates))
	for _, reqID := range candidates {
		if seen[reqID] {
			continue
		}
		seen[reqID] = true
		for idx := range c.records.Forwards {
			row := c.records.Forwards[idx]
			if row.RequestID == reqID && row.DeviceID == device && row.Notification != nil {
				matched = append(matched, orderedForward{requestID: reqID, order: row.Order, index: idx})
				break
			}
		}
	}
	c.recordsMu.Unlock()
	slices.SortFunc(matched, func(a, b orderedForward) int {
		if a.order != b.order {
			if a.order < b.order {
				return -1
			}
			return 1
		}
		return a.index - b.index
	})
	ordered := make([]string, len(matched))
	for i, item := range matched {
		ordered[i] = item.requestID
	}
	return ordered
}

func (c *deviceController) receivePeerEvent(ctx context.Context, member *deviceMember, event object) error {
	device := member.peer.DeviceID
	task, turn := notificationDeviceIdentity(event, 0)
	for _, request := range c.pendingPeerEventRequests(device, event) {
		if err := c.changeRecords(func(records *deviceRecords) {
			records.associateReceipt(device, request, event)
		}); err != nil {
			return err
		}
		if err := c.bindForwardResult(ctx, member, request, event); err != nil {
			if deviceBindingOwnershipRejected(err) {
				recordLog("WARN", err.Error(), nil)
				if clearErr := c.changeRecords(func(records *deviceRecords) {
					if row := records.forward(request); row != nil && row.DeviceID == device {
						row.Notification = nil
					}
				}); clearErr != nil {
					recordLog("WARN", clearErr.Error(), nil)
				}
				continue
			}
			return err
		}
	}
	source, known, err := c.resolveNotificationDeviceSource(device, task, turn)
	if err != nil {
		return err
	}
	if known {
		return receiveNotificationDeviceEvent(ctx, c.service, device, source, event)
	}
	return nil
}

const devicePendingReconcileBatch = 64
const devicePendingRetryMaxAttempts = 8

var devicePendingRetryBase = 2 * time.Second
var devicePendingRetryMax = 60 * time.Second

func devicePendingRetryDelay(attempt int) time.Duration {
	if attempt <= 1 {
		return devicePendingRetryBase
	}
	delay := devicePendingRetryBase
	for i := 1; i < attempt && delay < devicePendingRetryMax; i++ {
		delay *= 2
	}
	if delay > devicePendingRetryMax {
		return devicePendingRetryMax
	}
	return delay
}

func (c *deviceController) filterPendingForwardIDs(device string, ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	c.recordsMu.Lock()
	defer c.recordsMu.Unlock()
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if row := c.records.forward(id); row != nil && row.DeviceID == device && row.Notification != nil {
			out = append(out, id)
		}
	}
	return out
}

type deviceBindingKey struct {
	taskID string
	turnID string
}

type devicePendingOverride struct {
	sourceID string
	sentAt   string
	order    uint64
}

func (c *deviceController) pendingTaskOverrides(device string, nonSteering map[string]bool, activeSets ...[]string) map[string][]devicePendingOverride {
	active := map[string]bool{}
	for _, list := range activeSets {
		for _, id := range list {
			active[id] = true
		}
	}
	if len(active) == 0 {
		return nil
	}
	c.recordsMu.Lock()
	defer c.recordsMu.Unlock()
	var blocked map[string][]devicePendingOverride
	for _, row := range c.records.Forwards {
		if row.DeviceID != device || row.Notification == nil || !active[row.RequestID] || nonSteering[row.RequestID] {
			continue
		}
		if row.Op != "codex_send" && row.Op != "agent_send" {
			continue
		}
		if taskID := text(row.Notification, "taskId"); taskID != "" {
			if blocked == nil {
				blocked = map[string][]devicePendingOverride{}
			}
			blocked[taskID] = append(blocked[taskID], devicePendingOverride{
				sourceID: row.SourceID,
				sentAt:   row.SentAt,
				order:    row.Order,
			})
		}
	}
	return blocked
}

func deviceBindingDeferred(device, taskID, turnID string, overrides []devicePendingOverride) (bool, error) {
	if len(overrides) == 0 {
		return false, nil
	}
	b, err := readNotificationBinding(notificationDeviceKey(device, taskID), turnID)
	if err != nil || b == nil {
		return false, err
	}
	owner := text(b, "sourceId")
	for _, ov := range overrides {
		if owner != "" && ov.sourceID != owner {
			continue
		}
		cause := object{"at": ov.sentAt}
		if ov.order > 0 {
			cause["order"] = ov.order
		}
		if notificationBindingNewerThanCause(b, cause) {
			continue
		}
		return true, nil
	}
	return false, nil
}

func (c *deviceController) pendingForwardIDs(device string) []string {
	c.recordsMu.Lock()
	defer c.recordsMu.Unlock()
	var ids []string
	for i := len(c.records.Forwards) - 1; i >= 0; i-- {
		row := c.records.Forwards[i]
		if row.DeviceID == device && row.Notification != nil {
			ids = append(ids, row.RequestID)
		}
	}
	return ids
}

func deviceBindingOwnershipRejected(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return msg == "NOTIFICATION_SOURCE_MISMATCH" || msg == "NOTIFICATION_SOURCE_UNATTRIBUTED"
}

func validatedDeviceErrorObservation(row, value object) bool {
	if value == nil {
		return false
	}
	expectedTask, expectedTurn := text(row, "taskId"), text(row, "turnId")
	if expectedTask == "" || expectedTurn == "" {
		return false
	}
	task := str(dispatchFirstString(value["threadId"], value["taskId"], field(value["thread"], "id"), field(value["task"], "id")))
	if task != expectedTask {
		return false
	}
	observed := value
	if exact := find(value["turns"], "turnId", expectedTurn); exact != nil {
		observed = exact
	}
	if text(observed, "turnId") != expectedTurn {
		return false
	}
	return notificationTerminal(text(observed, "state"))
}

func (c *deviceController) reconcilePendingForwardBatch(ctx context.Context, member *deviceMember, ids []string, limit int, nonSteering map[string]bool) ([]string, []string, int, error) {
	if len(ids) == 0 || limit <= 0 {
		return nil, nil, 0, nil
	}
	count := min(len(ids), limit)
	batch, remaining := ids[:count], ids[count:]
	device := member.peer.DeviceID
	var retryable []string
	bound := 0
	for i := len(batch) - 1; i >= 0; i-- {
		member.mu.RLock()
		online := member.status.online
		member.mu.RUnlock()
		if !online {
			unprocessed := append(slices.Clone(batch[:i+1]), remaining...)
			return unprocessed, retryable, bound, nil
		}
		requestID := batch[i]
		if nonSteering != nil {
			delete(nonSteering, requestID)
		}
		c.recordsMu.Lock()
		row := c.records.forward(requestID)
		pending := row != nil && row.DeviceID == device && row.Notification != nil
		c.recordsMu.Unlock()
		if !pending {
			continue
		}
		receipt, isError, err := c.peerControlCall(ctx, member, "act", "receipt", object{"requestId": requestID, "action": "read"})
		if err != nil {
			retryable = append(retryable, requestID)
			continue
		}
		value := obj(receipt)
		if value == nil {
			retryable = append(retryable, requestID)
			continue
		}
		if isError {
			if text(value, "requestId") == requestID && deviceForwardTerminalFailureState(text(value, "state")) {
				if err := c.changeRecords(func(records *deviceRecords) {
					if row := records.forward(requestID); row != nil && row.DeviceID == device {
						row.Outcome = "failed"
						row.Notification = nil
					}
				}); err != nil {
					recordLog("WARN", err.Error(), nil)
					retryable = append(retryable, requestID)
				}
				continue
			}
			retryable = append(retryable, requestID)
			continue
		}
		resolved := value
		task, turn := notificationDeviceIdentity(value, 0)
		if turn == "" {
			if queueID := str(dispatchFirstString(value["queueId"], field(value["result"], "queueId"))); queueID != "" {
				if queued, qErr := c.peerControlRequest(ctx, member, "query", "codex_queue", object{"queueId": queueID}); qErr == nil {
					if item := find(field(queued, "items"), "queueId", queueID); item != nil {
						if text(item, "turnId") != "" {
							resolved = item
							task, turn = notificationDeviceIdentity(item, 0)
						} else if slices.Contains([]string{"failed", "cancelled"}, text(item, "state")) {
							if err := c.changeRecords(func(records *deviceRecords) {
								if row := records.forward(requestID); row != nil && row.DeviceID == device {
									row.Outcome = "failed"
									row.Notification = nil
								}
							}); err != nil {
								recordLog("WARN", err.Error(), nil)
								retryable = append(retryable, requestID)
							}
							continue
						} else if slices.Contains([]string{"queued", "blocked"}, text(item, "state")) {
							if nonSteering != nil {
								nonSteering[requestID] = true
							}
						}
					}
				}
			}
		}
		if task != "" || text(value, "threadId") != "" || text(value, "taskId") != "" {
			if err := c.changeRecords(func(records *deviceRecords) {
				records.associateReceipt(device, requestID, resolved)
				if row := records.forward(requestID); row != nil && row.DeviceID == device {
					if state := text(value, "state"); state == "completed" || state == "failed" {
						row.Outcome = state
					}
				}
			}); err != nil {
				recordLog("WARN", err.Error(), nil)
				retryable = append(retryable, requestID)
				continue
			}
		}
		if turn != "" {
			if err := c.bindForwardResult(ctx, member, requestID, resolved); err != nil {
				recordLog("WARN", err.Error(), nil)
				if deviceBindingOwnershipRejected(err) {
					if clearErr := c.changeRecords(func(records *deviceRecords) {
						if row := records.forward(requestID); row != nil && row.DeviceID == device {
							row.Notification = nil
						}
					}); clearErr != nil {
						recordLog("WARN", clearErr.Error(), nil)
					}
				} else {
					retryable = append(retryable, requestID)
				}
				continue
			}
			bound++
			continue
		}
		if deviceForwardTerminalNoTurn(value) {
			outcome := "completed"
			if deviceForwardTerminalFailureState(text(value, "state")) {
				outcome = "failed"
			}
			if err := c.changeRecords(func(records *deviceRecords) {
				if row := records.forward(requestID); row != nil && row.DeviceID == device {
					row.Outcome = outcome
					row.Notification = nil
				}
			}); err != nil {
				recordLog("WARN", err.Error(), nil)
				retryable = append(retryable, requestID)
			}
			continue
		}
		retryable = append(retryable, requestID)
	}
	return remaining, retryable, bound, nil
}

func (c *deviceController) reconcileDeviceBindings(ctx context.Context, member *deviceMember, deferredTasks map[string][]devicePendingOverride, only map[deviceBindingKey]bool) ([]deviceBindingKey, int, error) {
	device := member.peer.DeviceID
	bindings, err := openNotificationDeviceBindings(device)
	if err != nil {
		return nil, 0, err
	}
	var retryable []deviceBindingKey
	seenRetry := map[deviceBindingKey]bool{}
	addRetry := func(key deviceBindingKey) {
		if !seenRetry[key] {
			seenRetry[key] = true
			retryable = append(retryable, key)
		}
	}
	reconciled := 0
	for _, value := range bindings {
		member.mu.RLock()
		online := member.status.online
		member.mu.RUnlock()
		if !online {
			break
		}
		row := obj(value)
		key := deviceBindingKey{taskID: text(row, "taskId"), turnID: text(row, "turnId")}
		if only != nil && !only[key] {
			continue
		}
		if overrides := deferredTasks[key.taskID]; len(overrides) > 0 {
			deferred, dErr := deviceBindingDeferred(device, key.taskID, key.turnID, overrides)
			if dErr != nil {
				recordLog("WARN", dErr.Error(), nil)
				addRetry(key)
				continue
			}
			if deferred {
				addRetry(key)
				continue
			}
		}
		source, known, err := c.resolveNotificationDeviceSource(device, key.taskID, key.turnID)
		if err != nil {
			recordLog("WARN", err.Error(), nil)
			addRetry(key)
			continue
		}
		if !known || source != row["sourceId"] {
			continue
		}
		status, isError, err := c.peerControlCall(ctx, member, "query", text(row, "op"), obj(row["args"]))
		statusObj := obj(status)
		if err != nil || statusObj == nil || (isError && !validatedDeviceErrorObservation(row, statusObj)) {
			if err := markNotificationDeviceUnavailable(device, row); err != nil {
				recordLog("WARN", err.Error(), nil)
			}
			addRetry(key)
			continue
		}
		if err := reconcileNotificationDevice(ctx, c.service, device, source, row, statusObj); err != nil {
			recordLog("WARN", err.Error(), nil)
			addRetry(key)
			continue
		}
		reconciled++
	}
	return retryable, reconciled, nil
}

func (c *deviceController) reconcilePeerEvents(ctx context.Context, member *deviceMember) error {
	device := member.peer.DeviceID
	remaining := c.pendingForwardIDs(device)
	nonSteering := map[string]bool{}
	var retryable []string
	for len(remaining) > 0 {
		member.mu.RLock()
		online := member.status.online
		member.mu.RUnlock()
		if !online {
			break
		}
		var retried []string
		var err error
		remaining, retried, _, err = c.reconcilePendingForwardBatch(ctx, member, remaining, devicePendingReconcileBatch, nonSteering)
		if err != nil {
			return err
		}
		retryable = append(retryable, retried...)
	}
	deferredTasks := c.pendingTaskOverrides(device, nonSteering, remaining, retryable)
	_, _, err := c.reconcileDeviceBindings(ctx, member, deferredTasks, nil)
	return err
}

func (c *deviceController) pollPeerEvents(ctx context.Context, member *deviceMember) {
	var epoch, cursor any
	var pendingPass []string
	var retryQueue []string
	nonSteering := map[string]bool{}
	bindingRetry := map[deviceBindingKey]bool{}
	var nextRetryAt time.Time
	retryAttempts := 0
	unavailable := false
	device := member.peer.DeviceID
	unavailableStatus := func() {
		if !unavailable {
			_ = markNotificationDeviceUnavailable(device, nil)
			unavailable = true
		}
	}
	resetRecovery := func() {
		pendingPass = nil
		retryQueue = nil
		clear(nonSteering)
		clear(bindingRetry)
		retryAttempts = 0
		nextRetryAt = time.Time{}
	}
	scheduleRetry := func(hadProgress bool) {
		if len(pendingPass) != 0 {
			return
		}
		retryQueue = c.filterPendingForwardIDs(device, retryQueue)
		if len(retryQueue) == 0 && len(bindingRetry) == 0 {
			clear(nonSteering)
			retryAttempts = 0
			nextRetryAt = time.Time{}
			return
		}
		if hadProgress {
			retryAttempts = 1
		} else {
			retryAttempts++
		}
		if retryAttempts > devicePendingRetryMaxAttempts {
			retryQueue = nil
			clear(nonSteering)
			clear(bindingRetry)
			retryAttempts = 0
			nextRetryAt = time.Time{}
			return
		}
		nextRetryAt = time.Now().Add(devicePendingRetryDelay(retryAttempts))
	}
	for ctx.Err() == nil {
		member.mu.RLock()
		online, changed := member.status.online, member.changed
		member.mu.RUnlock()
		if !online {
			unavailableStatus()
			cursor = nil
			resetRecovery()
			select {
			case <-ctx.Done():
				return
			case <-changed:
				continue
			}
		}
		wait := 0
		if cursor != nil && len(pendingPass) == 0 {
			wait = devicePeerEventWaitMS
			if (len(retryQueue) > 0 || len(bindingRetry) > 0) && !nextRetryAt.IsZero() {
				remain := time.Until(nextRetryAt)
				if remain <= 0 {
					wait = 1
				} else if ms := int(remain.Milliseconds()); ms < wait {
					wait = max(ms, 1)
				}
			}
		}
		result, err := c.peerEventRequest(ctx, member, devicePeerTaskEvents, object{"cursor": cursor, "epoch": epoch, "waitMs": wait})
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			recordLog("WARN", "Member events: "+err.Error(), nil)
			unavailableStatus()
			cursor = nil
			resetRecovery()
			timer := time.NewTimer(2 * time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
				continue
			}
		}
		unavailable = false
		if cursor == nil || field(result, "gap") == true || field(result, "epoch") != epoch {
			resetRecovery()
			pendingPass = c.pendingForwardIDs(device)
			var retried []string
			var bound int
			var err error
			pendingPass, retried, bound, err = c.reconcilePendingForwardBatch(ctx, member, pendingPass, devicePendingReconcileBatch, nonSteering)
			if err != nil {
				recordLog("WARN", err.Error(), nil)
			}
			retryQueue = append(retryQueue, retried...)
			deferredTasks := c.pendingTaskOverrides(device, nonSteering, pendingPass, retryQueue)
			retryBindings, _, err := c.reconcileDeviceBindings(ctx, member, deferredTasks, nil)
			if err != nil {
				recordLog("WARN", err.Error(), nil)
			}
			for _, key := range retryBindings {
				bindingRetry[key] = true
			}
			scheduleRetry(bound > 0)
		}
		failed := false
		for _, row := range arr(field(result, "events")) {
			if err := c.receivePeerEvent(ctx, member, obj(field(row, "event"))); err != nil {
				recordLog("WARN", err.Error(), nil)
				failed = true
			}
		}
		if !failed && cursor != nil {
			retryDue := len(pendingPass) == 0 && (len(retryQueue) > 0 || len(bindingRetry) > 0) && !nextRetryAt.IsZero() && !time.Now().Before(nextRetryAt)
			if retryDue && len(retryQueue) > 0 {
				clear(nonSteering)
				pendingPass = c.filterPendingForwardIDs(device, retryQueue)
				retryQueue = nil
				nextRetryAt = time.Time{}
			}
			if len(pendingPass) > 0 || retryDue {
				hadProgress := false
				bound := 0
				if len(pendingPass) > 0 {
					beforeCount := len(pendingPass)
					var retried []string
					var err error
					pendingPass, retried, bound, err = c.reconcilePendingForwardBatch(ctx, member, pendingPass, devicePendingReconcileBatch, nonSteering)
					if err != nil {
						recordLog("WARN", err.Error(), nil)
					}
					retryQueue = append(retryQueue, retried...)
					processed := beforeCount - len(pendingPass)
					if bound > 0 || processed > len(retried) {
						hadProgress = true
					}
				}
				if bound > 0 || (len(bindingRetry) > 0 && (hadProgress || retryDue)) {
					var only map[deviceBindingKey]bool
					if bound == 0 {
						only = bindingRetry
					}
					deferredTasks := c.pendingTaskOverrides(device, nonSteering, pendingPass, retryQueue)
					retryBindings, reconciled, err := c.reconcileDeviceBindings(ctx, member, deferredTasks, only)
					if err != nil {
						recordLog("WARN", err.Error(), nil)
					}
					clear(bindingRetry)
					for _, key := range retryBindings {
						bindingRetry[key] = true
					}
					if reconciled > 0 {
						hadProgress = true
					}
				}
				scheduleRetry(hadProgress)
			}
		}
		epoch, cursor = field(result, "epoch"), field(result, "cursor")
		if failed {
			cursor = nil
		}
	}
}

func notificationObservePeer(source string, event object) { peerEvents.publish(source, event) }

func deviceAcknowledgeRead(_ context.Context, device, source, op string, args object, value any) error {
	return acknowledgeNotificationDeviceRead(device, source, op, args, obj(value))
}
