package api

import (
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

type lawyerDTO struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	FirmID string `json:"firm_id"`
	Title  string `json:"title"`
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
	StartAt      string `json:"start_at"`
	Status       string `json:"status"`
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
		ID:           a.ID,
		LawyerID:     a.LawyerID,
		StartMS:      a.StartMS,
		StartAt:      time.UnixMilli(a.StartMS).In(h.cfg.Location).Format(time.RFC3339),
		Status:       a.Status,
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
	out := make([]lawyerDTO, len(lawyers))
	for i, l := range lawyers {
		out[i] = toLawyerDTO(l)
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
	localNow := now.In(h.cfg.Location)
	today := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, h.cfg.Location)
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
	openMin := h.cfg.SlotOpenHour * 60
	closeMin := h.cfg.SlotCloseHour * 60
	slots := make([]slotDTO, 0, (closeMin-openMin)/h.cfg.SlotMinutes)
	for m := openMin; m < closeMin; m += h.cfg.SlotMinutes {
		startMS := dayStart + int64(m)*60000
		status := "free"
		if _, busy := takenSet[startMS]; busy {
			status = "taken"
		} else if startMS <= nowMS {
			status = "past"
		}
		slots = append(slots, slotDTO{
			StartMS: startMS,
			Label:   fmt.Sprintf("%02d:%02d", m/60, m%60),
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

// --- POST /v1/appointments ---------------------------------------------

type bookRequest struct {
	LawyerID     string `json:"lawyer_id"`
	StartMS      int64  `json:"start_ms"`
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
	raw, err := json.Marshal([]any{req.LawyerID, req.StartMS, req.ContactName, req.ContactPhone, req.Note})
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
