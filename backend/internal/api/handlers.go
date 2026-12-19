package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Helixzhang/pgd1/backend/internal/store"
)

// phonePattern is a mainland mobile number. Kept here rather than in the
// mini-program so a booking without a reachable phone cannot be created.
var phonePattern = regexp.MustCompile(`^1[3-9][0-9]{9}$`)

// idemKeyPattern keeps the idempotency key inside printable ASCII, so it cannot
// collide with anything a log or a header parser mangles.
var idemKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)

// Consultation modes. The appointments column constrains exactly these two.
const (
	ModeOnsite = "onsite"
	ModeOnline = "online"
)

type lawyerDTO struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	FirmID string `json:"firm_id"`
	Title  string `json:"title"`
	// NextStartMS is the first free slot in the next week, or 0 when the whole
	// window is booked. The client shows it as "next available", which it could
	// otherwise only learn by asking for every day of every lawyer.
	NextStartMS int64 `json:"next_start_ms"`
}

type slotDTO struct {
	StartMS int64  `json:"start_ms"`
	Label   string `json:"label"`
	Status  string `json:"status"`
}

type appointmentDTO struct {
	ID           string `json:"id"`
	LawyerID     string `json:"lawyer_id"`
	StartMS      int64  `json:"start_ms"`
	EndMS        int64  `json:"end_ms"`
	StartAt      string `json:"start_at"`
	Status       string `json:"status"`
	Mode         string `json:"mode"`
	ContactName  string `json:"contact_name"`
	ContactPhone string `json:"contact_phone"`
	Note         string `json:"note"`
	CreatedMS    int64  `json:"created_ms"`
	UpdatedMS    int64  `json:"updated_ms"`
}

func toLawyerDTO(l store.Lawyer) lawyerDTO {
	return lawyerDTO{ID: l.ID, Name: l.Name, FirmID: l.FirmID, Title: l.Title}
}

func (h *handler) toAppointmentDTO(a store.Appointment) appointmentDTO {
	return appointmentDTO{
		ID:       a.ID,
		LawyerID: a.LawyerID,
		StartMS:  a.StartMS,
		// Derived from the configured slot length: the stored row keeps the start,
		// and one source for the length keeps the grid and the record consistent.
		EndMS:        a.StartMS + int64(h.cfg.SlotMinutes)*60000,
		StartAt:      time.UnixMilli(a.StartMS).In(h.cfg.Location).Format(time.RFC3339),
		Status:       a.Status,
		Mode:         a.Mode,
		ContactName:  a.ContactName,
		ContactPhone: a.ContactPhone,
		Note:         a.Note,
		CreatedMS:    a.CreatedMS,
		UpdatedMS:    a.UpdatedMS,
	}
}

// internal logs the cause and answers without it: a driver message can contain
// SQL text, which is not something to hand a client.
func (h *handler) internal(w http.ResponseWriter, op string, err error) {
	h.log.Error("backend failure", "op", op, "err", err)
	fail(w, http.StatusInternalServerError, "INTERNAL", "服务暂时不可用")
}

// --- GET /v1/lawyers ---------------------------------------------------

func (h *handler) listLawyers(w http.ResponseWriter, r *http.Request) {
	lawyers, err := h.cfg.Store.Lawyers(r.Context(), strings.TrimSpace(r.URL.Query().Get("firm_id")))
	if err != nil {
		h.internal(w, "list lawyers", err)
		return
	}
	next, err := h.nextStarts(r.Context(), lawyers)
	if err != nil {
		h.internal(w, "next slots", err)
		return
	}
	out := make([]lawyerDTO, len(lawyers))
	for i, l := range lawyers {
		out[i] = toLawyerDTO(l)
		out[i].NextStartMS = next[l.ID]
	}
	ok(w, http.StatusOK, map[string]any{"lawyers": out})
}

// --- GET /v1/slots -----------------------------------------------------

func (h *handler) listSlots(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	lawyerID := strings.TrimSpace(q.Get("lawyer_id"))
	if lawyerID == "" {
		fail(w, http.StatusBadRequest, "INVALID_REQUEST", "缺少 lawyer_id")
		return
	}
	dateStr := strings.TrimSpace(q.Get("date"))
	day, err := time.ParseInLocation("2006-01-02", dateStr, h.cfg.Location)
	if err != nil {
		fail(w, http.StatusBadRequest, "INVALID_REQUEST", "date 需为 YYYY-MM-DD")
		return
	}
	now := h.cfg.Now()
	today := h.localDayStart(now)
	if day.Before(today) || day.After(today.AddDate(0, 0, h.cfg.BookWindowDays)) {
		fail(w, http.StatusBadRequest, "DATE_OUT_OF_RANGE",
			fmt.Sprintf("可选日期为今天起 %d 天内", h.cfg.BookWindowDays))
		return
	}
	lawyer, err := h.cfg.Store.Lawyer(r.Context(), lawyerID)
	if err != nil {
		h.internal(w, "lawyer lookup", err)
		return
	}
	if lawyer == nil {
		fail(w, http.StatusNotFound, "LAWYER_NOT_FOUND", "律师不存在或已停用")
		return
	}
	dayStart := day.UnixMilli()
	dayEnd := day.AddDate(0, 0, 1).UnixMilli()
	taken, err := h.cfg.Store.TakenSlots(r.Context(), lawyerID, dayStart, dayEnd)
	if err != nil {
		h.internal(w, "taken slots", err)
		return
	}
	takenSet := make(map[int64]struct{}, len(taken))
	for _, ms := range taken {
		takenSet[ms] = struct{}{}
	}
	nowMS := now.UnixMilli()
	starts := h.gridStarts(dayStart)
	slots := make([]slotDTO, 0, len(starts))
	for _, startMS := range starts {
		status := "free"
		if _, busy := takenSet[startMS]; busy {
			status = "taken"
		} else if startMS <= nowMS {
			status = "past"
		}
		slots = append(slots, slotDTO{
			StartMS: startMS,
			Label:   time.UnixMilli(startMS).In(h.cfg.Location).Format("15:04"),
			Status:  status,
		})
	}
	ok(w, http.StatusOK, map[string]any{
		"date":         day.Format("2006-01-02"),
		"slot_minutes": h.cfg.SlotMinutes,
		"lawyer":       toLawyerDTO(*lawyer),
		"slots":        slots,
	})
}

// --- GET /v1/slots/summary ---------------------------------------------

// nextWindowDays is how far ahead the "next available" hint and the default
// summary look. The grid is uniform across lawyers, so a summary is arithmetic
// over one taken-set instead of one request per day per lawyer.
const nextWindowDays = 7

// localDayStart rounds t down to midnight in the grid's zone.
func (h *handler) localDayStart(t time.Time) time.Time {
	t = t.In(h.cfg.Location)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, h.cfg.Location)
}

// gridStarts lists every slot start of one local day, in order.
func (h *handler) gridStarts(dayStartMS int64) []int64 {
	openMin := h.cfg.SlotOpenHour * 60
	closeMin := h.cfg.SlotCloseHour * 60
	starts := make([]int64, 0, (closeMin-openMin)/h.cfg.SlotMinutes)
	for m := openMin; m < closeMin; m += h.cfg.SlotMinutes {
		starts = append(starts, dayStartMS+int64(m)*60000)
	}
	return starts
}

// takenSet buckets confirmed slots by lawyer, so the grid loops stay in memory.
func (h *handler) takenSet(ctx context.Context, fromMS, toMS int64) (map[string]map[int64]struct{}, error) {
	taken, err := h.cfg.Store.TakenSlotsRange(ctx, fromMS, toMS)
	if err != nil {
		return nil, err
	}
	set := make(map[string]map[int64]struct{}, len(taken))
	for _, slot := range taken {
		byStart := set[slot.LawyerID]
		if byStart == nil {
			byStart = make(map[int64]struct{}, 4)
			set[slot.LawyerID] = byStart
		}
		byStart[slot.StartMS] = struct{}{}
	}
	return set, nil
}

// nextStarts maps each lawyer to its first free slot in the next
// nextWindowDays days. A lawyer with a full window is absent from the map.
func (h *handler) nextStarts(ctx context.Context, lawyers []store.Lawyer) (map[string]int64, error) {
	out := make(map[string]int64, len(lawyers))
	if len(lawyers) == 0 {
		return out, nil
	}
	now := h.cfg.Now()
	today := h.localDayStart(now)
	busy, err := h.takenSet(ctx, today.UnixMilli(), today.AddDate(0, 0, nextWindowDays).UnixMilli())
	if err != nil {
		return nil, err
	}
	nowMS := now.UnixMilli()
	for d := 0; d < nextWindowDays; d++ {
		starts := h.gridStarts(today.AddDate(0, 0, d).UnixMilli())
		for _, startMS := range starts {
			if startMS <= nowMS {
				continue
			}
			for _, lawyer := range lawyers {
				if _, found := out[lawyer.ID]; found {
					continue
				}
				if _, held := busy[lawyer.ID][startMS]; held {
					continue
				}
				out[lawyer.ID] = startMS
			}
		}
	}
	return out, nil
}

func (h *handler) slotSummary(w http.ResponseWriter, r *http.Request) {
	days := nextWindowDays
	if raw := r.URL.Query().Get("days"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > h.cfg.BookWindowDays {
			fail(w, http.StatusBadRequest, "INVALID_REQUEST",
				fmt.Sprintf("days 需为 1-%d 的整数", h.cfg.BookWindowDays))
			return
		}
		days = n
	}
	lawyers, err := h.cfg.Store.Lawyers(r.Context(), strings.TrimSpace(r.URL.Query().Get("lawyer_id")))
	if err != nil {
		h.internal(w, "summary lawyers", err)
		return
	}
	now := h.cfg.Now()
	today := h.localDayStart(now)
	busy, err := h.takenSet(r.Context(), today.UnixMilli(), today.AddDate(0, 0, days).UnixMilli())
	if err != nil {
		h.internal(w, "summary slots", err)
		return
	}
	nowMS := now.UnixMilli()
	open := 0
	for d := 0; d < days; d++ {
		for _, startMS := range h.gridStarts(today.AddDate(0, 0, d).UnixMilli()) {
			if startMS <= nowMS {
				continue
			}
			for _, lawyer := range lawyers {
				if _, held := busy[lawyer.ID][startMS]; held {
					continue
				}
				open++
			}
		}
	}
	ok(w, http.StatusOK, map[string]any{
		"days":         days,
		"lawyers":      len(lawyers),
		"slot_minutes": h.cfg.SlotMinutes,
		"open_slots":   open,
	})
}

// --- POST /v1/appointments ---------------------------------------------

type bookRequest struct {
	LawyerID     string `json:"lawyer_id"`
	StartMS      int64  `json:"start_ms"`
	Mode         string `json:"mode"`
	ContactName  string `json:"contact_name"`
	ContactPhone string `json:"contact_phone"`
	Note         string `json:"note"`
}

func (h *handler) book(w http.ResponseWriter, r *http.Request) {
	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if !idemKeyPattern.MatchString(idemKey) {
		fail(w, http.StatusBadRequest, "INVALID_REQUEST",
			"请求头 Idempotency-Key 缺失或非法（1-64 位 [A-Za-z0-9._:-]）")
		return
	}
	var req bookRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.LawyerID = strings.TrimSpace(req.LawyerID)
	req.Mode = strings.ToLower(strings.TrimSpace(req.Mode))
	if req.Mode == "" {
		// A client that predates the field gets the default the column declares.
		req.Mode = ModeOnsite
	}
	req.ContactName = strings.TrimSpace(req.ContactName)
	req.ContactPhone = strings.TrimSpace(req.ContactPhone)
	req.Note = strings.TrimSpace(req.Note)
	if msg := h.validateBooking(req); msg != "" {
		fail(w, http.StatusBadRequest, "INVALID_REQUEST", msg)
		return
	}
	lawyer, err := h.cfg.Store.Lawyer(r.Context(), req.LawyerID)
	if err != nil {
		h.internal(w, "lawyer lookup", err)
		return
	}
	if lawyer == nil {
		fail(w, http.StatusNotFound, "LAWYER_NOT_FOUND", "律师不存在或已停用")
		return
	}

	nowMS := h.cfg.Now().UnixMilli()
	row, outcome, err := h.cfg.Store.Book(r.Context(), store.BookInput{
		ID:           newID("ap"),
		LawyerID:     req.LawyerID,
		UserID:       userFrom(r.Context()),
		StartMS:      req.StartMS,
		Mode:         req.Mode,
		IdemKey:      idemKey,
		PayloadHash:  payloadHash(req),
		ContactName:  req.ContactName,
		ContactPhone: req.ContactPhone,
		Note:         req.Note,
		EventID:      newID("ev"),
		NowMS:        nowMS,
	})
	if err != nil {
		h.internal(w, "book", err)
		return
	}
	switch outcome {
	case store.OutcomeBooked:
		ok(w, http.StatusCreated, map[string]any{"appointment": h.toAppointmentDTO(row)})
	case store.OutcomeReplayed:
		w.Header().Set("Idempotent-Replay", "true")
		ok(w, http.StatusOK, map[string]any{"appointment": h.toAppointmentDTO(row)})
	case store.OutcomeSlotTaken:
		fail(w, http.StatusConflict, "SLOT_TAKEN", "该时段已被预约，请选择其他时间")
	case store.OutcomeIdemConflict:
		fail(w, http.StatusConflict, "IDEMPOTENT_CONFLICT",
			"该 Idempotency-Key 已用于另一笔预约，或对应预约已取消；请换一个新的 key")
	default:
		h.internal(w, "book", fmt.Errorf("unknown outcome %q", outcome))
	}
}

// validateBooking answers with the first problem it finds, or "" when the
// request is bookable.
func (h *handler) validateBooking(req bookRequest) string {
	if req.LawyerID == "" {
		return "缺少 lawyer_id"
	}
	if len(req.LawyerID) > 64 {
		return "lawyer_id 过长"
	}
	if req.StartMS <= 0 || req.StartMS > maxSafeInt {
		return "start_ms 必须是 2^53 以内的正整数"
	}
	if req.Mode != ModeOnsite && req.Mode != ModeOnline {
		return "mode 需为 onsite 或 online"
	}
	if req.ContactName == "" {
		return "缺少 contact_name"
	}
	if utf8.RuneCountInString(req.ContactName) > 32 {
		return "contact_name 超过 32 字"
	}
	if !phonePattern.MatchString(req.ContactPhone) {
		return "contact_phone 需为 11 位手机号"
	}
	if utf8.RuneCountInString(req.Note) > 500 {
		return "note 超过 500 字"
	}
	now := h.cfg.Now()
	if req.StartMS <= now.UnixMilli() {
		return "不能预约当前或过去的时间"
	}
	if req.StartMS > now.AddDate(0, 0, h.cfg.BookWindowDays).UnixMilli() {
		return fmt.Sprintf("只能预约 %d 天内的时段", h.cfg.BookWindowDays)
	}
	slot := time.UnixMilli(req.StartMS).In(h.cfg.Location)
	if slot.Second() != 0 || slot.Nanosecond() != 0 {
		return "start_ms 必须对齐到整分钟"
	}
	openMin := h.cfg.SlotOpenHour * 60
	closeMin := h.cfg.SlotCloseHour * 60
	minute := slot.Hour()*60 + slot.Minute()
	if minute < openMin || minute >= closeMin {
		return fmt.Sprintf("可预约时段为 %02d:00-%02d:00", h.cfg.SlotOpenHour, h.cfg.SlotCloseHour)
	}
	if (minute-openMin)%h.cfg.SlotMinutes != 0 {
		return fmt.Sprintf("start_ms 未对齐到 %d 分钟时段边界", h.cfg.SlotMinutes)
	}
	return ""
}

// payloadHash identifies what the client asked for, so a retry of the same
// request is recognised and a different one reusing the key is not.
func payloadHash(req bookRequest) string {
	raw, err := json.Marshal([]any{req.LawyerID, req.StartMS, req.Mode, req.ContactName, req.ContactPhone, req.Note})
	if err != nil {
		// Marshalling a fixed shape of strings and an int cannot fail.
		panic(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// --- POST /v1/appointments/{id}/cancel ---------------------------------

func (h *handler) cancelAppointment(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" || len(id) > 64 {
		fail(w, http.StatusBadRequest, "INVALID_REQUEST", "预约 id 非法")
		return
	}
	row, outcome, err := h.cfg.Store.Cancel(r.Context(), id, userFrom(r.Context()), newID("ev"), h.cfg.Now().UnixMilli())
	if err != nil {
		h.internal(w, "cancel", err)
		return
	}
	switch outcome {
	case store.OutcomeCancelled, store.OutcomeAlreadyCancelled:
		ok(w, http.StatusOK, map[string]any{
			"appointment": h.toAppointmentDTO(row),
			"idempotent":  outcome == store.OutcomeAlreadyCancelled,
		})
	case store.OutcomeNotFound:
		fail(w, http.StatusNotFound, "NOT_FOUND", "预约不存在或不属于当前用户")
	default:
		h.internal(w, "cancel", fmt.Errorf("unknown outcome %q", outcome))
	}
}

// --- GET /v1/appointments ----------------------------------------------

func (h *handler) listAppointments(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	activeOnly := q.Get("status") != "all"
	limit := 50
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100 {
			fail(w, http.StatusBadRequest, "INVALID_REQUEST", "limit 需为 1-100 的整数")
			return
		}
		limit = n
	}
	rows, err := h.cfg.Store.Appointments(r.Context(), userFrom(r.Context()), activeOnly, limit)
	if err != nil {
		h.internal(w, "list appointments", err)
		return
	}
	out := make([]appointmentDTO, len(rows))
	for i, row := range rows {
		out[i] = h.toAppointmentDTO(row)
	}
	ok(w, http.StatusOK, map[string]any{"appointments": out})
}

// newID builds an application-side TEXT primary key. D1 has no usable
// AUTOINCREMENT identity across a PostgreSQL swap, so the id is generated here.
func newID(prefix string) string {
	var raw [9]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(err)
	}
	return prefix + "_" + hex.EncodeToString(raw[:])
}
