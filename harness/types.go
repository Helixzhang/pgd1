package harness

import "time"

// Models mirror migrations/d1.sql and migrations/pg.sql exactly.

type Control struct {
	K string `gorm:"column:k;primaryKey;not null"`
	V string `gorm:"column:v;not null"`
}

func (Control) TableName() string { return "control" }

type Lawyer struct {
	ID           string        `gorm:"column:id;primaryKey;not null"`
	Name         string        `gorm:"column:name;not null"`
	FirmID       string        `gorm:"column:firm_id;not null"`
	Enabled      int           `gorm:"column:enabled;not null"`
	Appointments []Appointment `gorm:"foreignKey:LawyerID"`
}

func (Lawyer) TableName() string { return "lawyers" }

type Appointment struct {
	ID          string `gorm:"column:id;primaryKey;not null"`
	LawyerID    string `gorm:"column:lawyer_id;not null"`
	UserID      string `gorm:"column:user_id;not null"`
	StartMS     int64  `gorm:"column:start_ms;not null"`
	Status      string `gorm:"column:status;not null"`
	IdemKey     string `gorm:"column:idem_key;not null"`
	PayloadHash string `gorm:"column:payload_hash;not null"`
}

func (Appointment) TableName() string { return "appointments" }

type AuditEvent struct {
	EventID       string `gorm:"column:event_id;primaryKey;not null"`
	AppointmentID string `gorm:"column:appointment_id;not null"`
	Kind          string `gorm:"column:kind;not null"`
}

func (AuditEvent) TableName() string { return "audit_events" }

const (
	StatusPending   = "pending"
	StatusConfirmed = "confirmed"
	StatusCancelled = "cancelled"
)

// SlotStart returns the UTC instant of a half-hour slot anchored to Asia/Shanghai.
func SlotStart(day time.Time, hour, minute int) time.Time {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		loc = time.FixedZone("CST", 8*3600)
	}
	y, m, d := day.In(loc).Date()
	return time.Date(y, m, d, hour, minute, 0, 0, loc).UTC()
}
