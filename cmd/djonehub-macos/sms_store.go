package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/iniwex5/vohive/pkg/smscodec"
)

const (
	smsNotifiedVersion     = 1
	smsNotifiedLimit       = 2000
	smsIncompleteMaxAge    = 24 * time.Hour
	smsUnreadStorageStatus = 0
)

type smsStorageRef struct {
	Memory string
	Index  int
}

type smsStoredPDU struct {
	Memory    string
	Index     int
	Status    int
	Header    string
	PDU       string
	Sender    string
	Content   string
	Timestamp time.Time
	Concat    smscodec.ConcatInfo
	DecodeErr error
}

type smsPollBatch struct {
	Messages   []receivedSMS
	DeleteRefs []smsStorageRef
}

type smsNotifiedFile struct {
	Version int      `json:"version"`
	Keys    []string `json:"keys"`
}

type smsConcatKey struct {
	Sender  string
	Ref     int
	RefBits int
	Total   int
}

func smsNotifyID(item receivedSMS) string {
	sum := sha256.Sum256([]byte(smsCacheKey(item)))
	return hex.EncodeToString(sum[:])
}

func (a *app) loadSMSNotified() error {
	a.smsNotifyMu.Lock()
	defer a.smsNotifyMu.Unlock()
	return a.loadSMSNotifiedLocked()
}

func (a *app) loadSMSNotifiedLocked() error {
	if a.smsNotifiedLoaded {
		return nil
	}
	a.smsNotified = make(map[string]bool)
	if strings.TrimSpace(a.smsNotifiedPath) == "" {
		a.smsNotifiedLoaded = true
		return nil
	}
	data, err := os.ReadFile(a.smsNotifiedPath)
	if errors.Is(err, os.ErrNotExist) {
		a.smsNotifySeed = true
		a.smsNotifiedLoaded = true
		return nil
	}
	if err != nil {
		return fmt.Errorf("读取已通知短信记录失败: %w", err)
	}
	var saved smsNotifiedFile
	if err := json.Unmarshal(data, &saved); err != nil {
		return fmt.Errorf("解析已通知短信记录失败: %w", err)
	}
	a.smsNotifiedOrder = make([]string, 0, len(saved.Keys))
	for _, key := range saved.Keys {
		key = strings.TrimSpace(key)
		if key == "" || a.smsNotified[key] {
			continue
		}
		a.smsNotified[key] = true
		a.smsNotifiedOrder = append(a.smsNotifiedOrder, key)
	}
	a.smsNotifiedLoaded = true
	return nil
}

func (a *app) persistSMSNotifiedLocked() error {
	if strings.TrimSpace(a.smsNotifiedPath) == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(a.smsNotifiedPath), 0o700); err != nil {
		return fmt.Errorf("创建已通知短信目录失败: %w", err)
	}
	data, err := json.MarshalIndent(smsNotifiedFile{Version: smsNotifiedVersion, Keys: a.smsNotifiedOrder}, "", "  ")
	if err != nil {
		return fmt.Errorf("编码已通知短信记录失败: %w", err)
	}
	temporary := a.smsNotifiedPath + ".tmp"
	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		return fmt.Errorf("写入已通知短信记录失败: %w", err)
	}
	if err := os.Rename(temporary, a.smsNotifiedPath); err != nil {
		return fmt.Errorf("替换已通知短信记录失败: %w", err)
	}
	return nil
}

func (a *app) rememberSMSNotifiedLocked(id string) {
	if id == "" || a.smsNotified[id] {
		return
	}
	if a.smsNotified == nil {
		a.smsNotified = make(map[string]bool)
	}
	a.smsNotified[id] = true
	a.smsNotifiedOrder = append(a.smsNotifiedOrder, id)
	if extra := len(a.smsNotifiedOrder) - smsNotifiedLimit; extra > 0 {
		for _, stale := range a.smsNotifiedOrder[:extra] {
			delete(a.smsNotified, stale)
		}
		a.smsNotifiedOrder = append([]string(nil), a.smsNotifiedOrder[extra:]...)
	}
}

func (a *app) beginSMSNotifyBatch() bool {
	a.smsNotifyMu.Lock()
	defer a.smsNotifyMu.Unlock()
	if err := a.loadSMSNotifiedLocked(); err != nil {
		log.Printf("load notified SMS records: %v", err)
		a.smsNotifiedLoaded = true
		if a.smsNotified == nil {
			a.smsNotified = make(map[string]bool)
		}
	}
	return a.smsNotifySeed
}

func (a *app) finishSMSNotifyBatch(seeding bool) {
	a.smsNotifyMu.Lock()
	defer a.smsNotifyMu.Unlock()
	if seeding {
		a.smsNotifySeed = false
	}
	if err := a.persistSMSNotifiedLocked(); err != nil {
		log.Printf("persist notified SMS records: %v", err)
	}
}

// consumeSMSNotification records the message and reports whether this process
// should still push it. Restarted hubs skip leftovers that were already notified.
// seeding stays true for the whole first batch so every already-read leftover
// is suppressed together.
func (a *app) consumeSMSNotification(item receivedSMS, seeding bool) bool {
	if strings.HasPrefix(item.Sender, "已发送至 ") {
		return false
	}
	a.smsNotifyMu.Lock()
	defer a.smsNotifyMu.Unlock()
	if err := a.loadSMSNotifiedLocked(); err != nil {
		log.Printf("load notified SMS records: %v", err)
		a.smsNotifiedLoaded = true
		if a.smsNotified == nil {
			a.smsNotified = make(map[string]bool)
		}
	}
	id := smsNotifyID(item)
	if a.smsNotified[id] {
		return false
	}
	notify := !(seeding && item.alreadyRead)
	a.rememberSMSNotifiedLocked(id)
	return notify
}

func assembleUSBATSMS(stored []smsStoredPDU, now time.Time) smsPollBatch {
	batch := smsPollBatch{
		Messages:   make([]receivedSMS, 0, len(stored)),
		DeleteRefs: make([]smsStorageRef, 0, len(stored)),
	}
	groups := make(map[smsConcatKey][]smsStoredPDU)
	order := make([]smsConcatKey, 0)
	for _, item := range stored {
		if item.DecodeErr != nil {
			batch.Messages = append(batch.Messages, receivedSMS{
				Sender:    "PDU",
				Content:   fmt.Sprintf("[短信解析失败] %v\n%s", item.DecodeErr, item.PDU),
				Timestamp: now,
			})
			batch.DeleteRefs = append(batch.DeleteRefs, smsStorageRef{Memory: item.Memory, Index: item.Index})
			continue
		}
		if !item.Concat.IsConcat {
			batch.Messages = append(batch.Messages, receivedSMS{
				Sender: item.Sender, Content: item.Content, Timestamp: item.Timestamp,
				alreadyRead: item.Status != smsUnreadStorageStatus,
			})
			batch.DeleteRefs = append(batch.DeleteRefs, smsStorageRef{Memory: item.Memory, Index: item.Index})
			continue
		}
		key := smsConcatKey{Sender: item.Sender, Ref: item.Concat.Ref, RefBits: item.Concat.RefBits, Total: item.Concat.Total}
		if _, exists := groups[key]; !exists {
			order = append(order, key)
		}
		groups[key] = append(groups[key], item)
	}
	for _, key := range order {
		for _, fragments := range partitionConcatInstances(groups[key]) {
			message, refs, complete, stale := assembleUSBATConcat(fragments, now)
			if complete {
				batch.Messages = append(batch.Messages, message)
				batch.DeleteRefs = append(batch.DeleteRefs, refs...)
				log.Printf("USB AT long SMS reassembled: sender=%s segments=%d", key.Sender, key.Total)
				continue
			}
			if stale {
				batch.DeleteRefs = append(batch.DeleteRefs, refs...)
				log.Printf("USB AT stale incomplete SMS discarded: sender=%s segments=%d", key.Sender, key.Total)
			}
		}
	}
	sort.SliceStable(batch.Messages, func(i, j int) bool {
		return batch.Messages[i].Timestamp.After(batch.Messages[j].Timestamp)
	})
	return batch
}

func partitionConcatInstances(fragments []smsStoredPDU) [][]smsStoredPDU {
	instances := make([][]smsStoredPDU, 0)
	for _, fragment := range fragments {
		placed := false
		for i := range instances {
			if canJoinConcatInstance(instances[i], fragment) {
				instances[i] = append(instances[i], fragment)
				placed = true
				break
			}
		}
		if !placed {
			instances = append(instances, []smsStoredPDU{fragment})
		}
	}
	return instances
}

func canJoinConcatInstance(instance []smsStoredPDU, fragment smsStoredPDU) bool {
	for _, existing := range instance {
		if existing.Concat.Seq == fragment.Concat.Seq {
			if existing.Content == fragment.Content && existing.Timestamp.Equal(fragment.Timestamp) {
				continue
			}
			return false
		}
		if !concatTimestampsCompatible(existing.Timestamp, fragment.Timestamp) {
			return false
		}
	}
	return true
}

func concatTimestampsCompatible(left, right time.Time) bool {
	if left.IsZero() || right.IsZero() {
		return left.Equal(right)
	}
	delta := left.Sub(right)
	if delta < 0 {
		delta = -delta
	}
	return delta <= 2*time.Minute
}

func assembleUSBATConcat(fragments []smsStoredPDU, now time.Time) (receivedSMS, []smsStorageRef, bool, bool) {
	refs := make([]smsStorageRef, 0, len(fragments))
	bySeq := make(map[int]smsStoredPDU, len(fragments))
	alreadyRead := true
	var latest time.Time
	for _, fragment := range fragments {
		refs = append(refs, smsStorageRef{Memory: fragment.Memory, Index: fragment.Index})
		if fragment.Status == smsUnreadStorageStatus {
			alreadyRead = false
		}
		if fragment.Timestamp.After(latest) {
			latest = fragment.Timestamp
		}
		if fragment.Concat.Seq < 1 || fragment.Concat.Seq > fragment.Concat.Total {
			continue
		}
		if _, exists := bySeq[fragment.Concat.Seq]; !exists {
			bySeq[fragment.Concat.Seq] = fragment
		}
	}
	total := 0
	if len(fragments) > 0 {
		total = fragments[0].Concat.Total
	}
	if total > 0 && len(bySeq) == total {
		parts := make([]string, 0, total)
		var first smsStoredPDU
		for seq := 1; seq <= total; seq++ {
			fragment, ok := bySeq[seq]
			if !ok {
				return receivedSMS{}, refs, false, incompleteSMSStale(latest, now)
			}
			if seq == 1 {
				first = fragment
			}
			parts = append(parts, fragment.Content)
		}
		return receivedSMS{
			Sender: first.Sender, Content: strings.Join(parts, ""), Timestamp: first.Timestamp,
			alreadyRead: alreadyRead,
		}, refs, true, false
	}
	return receivedSMS{}, refs, false, incompleteSMSStale(latest, now)
}

func incompleteSMSStale(timestamp, now time.Time) bool {
	if timestamp.IsZero() || now.IsZero() {
		return false
	}
	return now.Sub(timestamp) > smsIncompleteMaxAge
}

func uniqueSMSStorageRefs(refs []smsStorageRef) []smsStorageRef {
	seen := make(map[string]bool, len(refs))
	out := make([]smsStorageRef, 0, len(refs))
	for _, ref := range refs {
		if ref.Memory == "" || ref.Index < 0 {
			continue
		}
		key := fmt.Sprintf("%s:%d", ref.Memory, ref.Index)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, ref)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Memory != out[j].Memory {
			return out[i].Memory < out[j].Memory
		}
		return out[i].Index > out[j].Index
	})
	return out
}
