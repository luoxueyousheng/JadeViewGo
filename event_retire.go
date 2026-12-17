//go:build windows || (linux && (amd64 || arm64) && !jadeview_cgo) || (linux && amd64 && cgo)

package jadeview

import "time"

// Protected by evMu alongside evSlots.
var retiringRequests = make(map[RequestID]int)

func reserveEventRetirement(event string, cbID uint32) int {
	if cbID == 0 {
		return -1
	}
	evMu.Lock()
	defer evMu.Unlock()
	for i, r := range evSlots {
		if r != nil && !r.retiring && r.event == event && r.cbID == cbID {
			r.retiring = true
			return i
		}
	}
	return -1
}

// OffWait 提交命名事件注销，返回可查询的请求 ID；0 表示未受理。
// 调用者用 GetRequestResult 等待成功，再用 ReleaseRequest 释放记录。
// 不要在被注销的回调内部等待自身完成。
func OffWait(event string, cbID uint32) RequestID {
	slot := reserveEventRetirement(event, cbID)
	if slot < 0 {
		return 0
	}
	id := nativeNamedOffWait(event, cbID)
	evMu.Lock()
	defer evMu.Unlock()
	if id == 0 {
		evSlots[slot].retiring = false
		return 0
	}
	retiringRequests[id] = slot
	return id
}

// Off 异步注销事件，SDK 在后台查询并释放注销请求。
func Off(event string, cbID uint32) bool {
	id := OffWait(event, cbID)
	if id == 0 {
		return false
	}
	go drainEventRequest(id)
	return true
}

// GetRequestResult 查询异步请求。若成功观察到命名事件注销完成，立即安全复用该回调槽。
func GetRequestResult(id RequestID) (RequestResult, int32) {
	r, code := nativeGetRequestResult(id)
	if code == StatusOK {
		observeEventRetirement(id, r.State)
	}
	return r, code
}

func observeEventRetirement(id RequestID, state RequestState) {
	if state != RequestSucceeded && state != RequestFailed && state != RequestCancelled {
		return
	}
	evMu.Lock()
	defer evMu.Unlock()
	if slot, ok := retiringRequests[id]; ok {
		delete(retiringRequests, id)
		if state == RequestSucceeded {
			evSlots[slot] = nil
		}
	}
}

// ReleaseRequest 释放请求记录。提前释放注销请求不代表回调已经退出。
func ReleaseRequest(id RequestID) int32 {
	evMu.Lock()
	_, tracked := retiringRequests[id]
	evMu.Unlock()
	if tracked {
		// Consume a successful result before removing the record, even if the
		// caller has not queried it yet. Never reuse a slot on uncertainty.
		_, _ = GetRequestResult(id)
	}
	code := nativeReleaseRequest(id)
	if tracked && code == StatusOK {
		evMu.Lock()
		delete(retiringRequests, id)
		evMu.Unlock()
	}
	return code
}

// 等待期间不占用原生回调线程，允许从自身的处理器中调用 Off。
func drainEventRequest(id RequestID) {
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(30 * time.Second)
	defer timer.Stop()
	defer ReleaseRequest(id)
	for {
		r, code := GetRequestResult(id)
		if code != StatusOK || r.State == RequestFailed || r.State == RequestCancelled || r.State == RequestSucceeded {
			return
		}
		select {
		case <-ticker.C:
		case <-timer.C:
			return
		}
	}
}

// OffImmediate 映射原生 jade_off：提交注销后立即返回。已进入的回调可能继续执行。
// 此接口没有完成请求，无法安全复用原槽位；槽位留空隔离到进程退出。
// 普通调用优先使用 Off，它会在后台等待原生确认后自动回收槽位。
func OffImmediate(event string, id uint32) bool {
	slot := reserveEventRetirement(event, id)
	if slot < 0 {
		return false
	}

	ok := nativeNamedOff(event, id)
	evMu.Lock()
	if ok {
		// 保留跳板占位，不保留用户 handler；已取到旧记录的回调持有独立引用。
		evSlots[slot] = &eventReg{retiring: true}
	} else {
		evSlots[slot].retiring = false
	}
	evMu.Unlock()
	return ok
}
