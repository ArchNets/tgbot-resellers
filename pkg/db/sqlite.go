package db

import (
	"database/sql"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

type User struct {
	TelegramID int64
	UserID     int64
	CreatedAt  int64
}

type RechargeRequest struct {
	ID            int64
	TelegramID    int64
	UserID        int64
	Amount        int64
	Status        string // "pending", "approved", "rejected"
	ReceiptFileID string
	CreatedAt     int64
}

type Plan struct {
	ID          int64
	SubscribeID int
	Name        string
	Price       int64
	Description string
}

type Staff struct {
	TelegramID  int64
	DisplayName string
	AddedAt     int64
}

type DB struct {
	conn *sql.DB
}

func NewDB(dbPath string) (*DB, error) {
	conn, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	db := &DB{conn: conn}
	if err := db.initSchema(); err != nil {
		conn.Close()
		return nil, err
	}

	return db, nil
}

func (db *DB) Close() error {
	return db.conn.Close()
}

func (db *DB) initSchema() error {
	usersTable := `
	CREATE TABLE IF NOT EXISTS users (
		telegram_id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL,
		created_at INTEGER NOT NULL
	);`

	rechargeTable := `
	CREATE TABLE IF NOT EXISTS recharge_requests (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		telegram_id INTEGER NOT NULL,
		user_id INTEGER NOT NULL,
		amount INTEGER NOT NULL,
		status TEXT NOT NULL CHECK(status IN ('pending', 'approved', 'rejected')),
		receipt_file_id TEXT NOT NULL,
		created_at INTEGER NOT NULL
	);`

	settingsTable := `
	CREATE TABLE IF NOT EXISTS settings (
		key TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);`

	plansTable := `
	CREATE TABLE IF NOT EXISTS plans (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		subscribe_id INTEGER NOT NULL,
		name TEXT NOT NULL,
		price INTEGER NOT NULL,
		description TEXT NOT NULL
	);`

	if _, err := db.conn.Exec(usersTable); err != nil {
		return fmt.Errorf("failed to create users table: %w", err)
	}

	if _, err := db.conn.Exec(rechargeTable); err != nil {
		return fmt.Errorf("failed to create recharge table: %w", err)
	}

	if _, err := db.conn.Exec(settingsTable); err != nil {
		return fmt.Errorf("failed to create settings table: %w", err)
	}

	if _, err := db.conn.Exec(plansTable); err != nil {
		return fmt.Errorf("failed to create plans table: %w", err)
	}

	tagMappingsTable := `
	CREATE TABLE IF NOT EXISTS tag_mappings (
		original_tag TEXT PRIMARY KEY,
		display_tag TEXT NOT NULL
	);`

	if _, err := db.conn.Exec(tagMappingsTable); err != nil {
		return fmt.Errorf("failed to create tag_mappings table: %w", err)
	}

	staffTable := `
	CREATE TABLE IF NOT EXISTS bot_staff (
		telegram_id INTEGER PRIMARY KEY,
		display_name TEXT NOT NULL,
		added_at INTEGER NOT NULL
	);`
	if _, err := db.conn.Exec(staffTable); err != nil {
		return fmt.Errorf("failed to create bot_staff table: %w", err)
	}

	rechargeNotifiedTable := `
	CREATE TABLE IF NOT EXISTS recharge_notified (
		order_id INTEGER PRIMARY KEY,
		status TEXT NOT NULL,
		notified_at INTEGER NOT NULL
	);`
	if _, err := db.conn.Exec(rechargeNotifiedTable); err != nil {
		return fmt.Errorf("failed to create recharge_notified table: %w", err)
	}

	reminderSentTable := `
	CREATE TABLE IF NOT EXISTS reminder_sent (
		sub_id INTEGER NOT NULL,
		threshold TEXT NOT NULL,
		sent_at INTEGER NOT NULL,
		PRIMARY KEY (sub_id, threshold)
	);`
	if _, err := db.conn.Exec(reminderSentTable); err != nil {
		return fmt.Errorf("failed to create reminder_sent table: %w", err)
	}

	return nil
}

// User CRUD
func (db *DB) GetUser(telegramID int64) (*User, error) {
	row := db.conn.QueryRow("SELECT telegram_id, user_id, created_at FROM users WHERE telegram_id = ?", telegramID)
	var u User
	if err := row.Scan(&u.TelegramID, &u.UserID, &u.CreatedAt); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &u, nil
}

func (db *DB) SaveUser(u *User) error {
	_, err := db.conn.Exec(`
		INSERT INTO users (telegram_id, user_id, created_at)
		VALUES (?, ?, ?)
		ON CONFLICT(telegram_id) DO UPDATE SET
			user_id = excluded.user_id;`,
		u.TelegramID, u.UserID, u.CreatedAt)
	return err
}

// Recharge Requests
func (db *DB) CreateRechargeRequest(req *RechargeRequest) (int64, error) {
	res, err := db.conn.Exec(`
		INSERT INTO recharge_requests (telegram_id, user_id, amount, status, receipt_file_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?);`,
		req.TelegramID, req.UserID, req.Amount, req.Status, req.ReceiptFileID, req.CreatedAt)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (db *DB) GetRechargeRequest(id int64) (*RechargeRequest, error) {
	row := db.conn.QueryRow(`
		SELECT id, telegram_id, user_id, amount, status, receipt_file_id, created_at
		FROM recharge_requests WHERE id = ?`, id)
	var r RechargeRequest
	if err := row.Scan(&r.ID, &r.TelegramID, &r.UserID, &r.Amount, &r.Status, &r.ReceiptFileID, &r.CreatedAt); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &r, nil
}

func (db *DB) UpdateRechargeStatus(id int64, status string) error {
	_, err := db.conn.Exec("UPDATE recharge_requests SET status = ? WHERE id = ?", status, id)
	return err
}

func (db *DB) UpdateRechargeStatusIfPending(id int64, status string) (bool, error) {
	res, err := db.conn.Exec(
		"UPDATE recharge_requests SET status = ? WHERE id = ? AND status = 'pending'",
		status, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (db *DB) RollbackRechargeStatusToPending(id int64, fromStatus string) error {
	_, err := db.conn.Exec("UPDATE recharge_requests SET status = 'pending' WHERE id = ? AND status = ?", id, fromStatus)
	return err
}


// Settings KV Store
func (db *DB) GetSetting(key string) (string, error) {
	row := db.conn.QueryRow("SELECT value FROM settings WHERE key = ?", key)
	var val string
	if err := row.Scan(&val); err != nil {
		if err == sql.ErrNoRows {
			return "", nil
		}
		return "", err
	}
	return val, nil
}

func (db *DB) SetSetting(key, val string) error {
	_, err := db.conn.Exec(`
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value;`,
		key, val)
	return err
}

// Plans DB Management
func (db *DB) GetPlans() ([]Plan, error) {
	rows, err := db.conn.Query("SELECT id, subscribe_id, name, price, description FROM plans")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var plans []Plan
	for rows.Next() {
		var p Plan
		if err := rows.Scan(&p.ID, &p.SubscribeID, &p.Name, &p.Price, &p.Description); err != nil {
			return nil, err
		}
		plans = append(plans, p)
	}
	return plans, nil
}

func (db *DB) SavePlan(p *Plan) (int64, error) {
	if p.ID == 0 {
		res, err := db.conn.Exec(`
			INSERT INTO plans (subscribe_id, name, price, description)
			VALUES (?, ?, ?, ?);`,
			p.SubscribeID, p.Name, p.Price, p.Description)
		if err != nil {
			return 0, err
		}
		return res.LastInsertId()
	} else {
		_, err := db.conn.Exec(`
			UPDATE plans SET subscribe_id = ?, name = ?, price = ?, description = ?
			WHERE id = ?;`,
			p.SubscribeID, p.Name, p.Price, p.Description, p.ID)
		return p.ID, err
	}
}

func (db *DB) DeletePlan(id int64) error {
	_, err := db.conn.Exec("DELETE FROM plans WHERE id = ?", id)
	return err
}

// Tag Display Mappings
func (db *DB) GetTagMapping(original string) (string, error) {
	row := db.conn.QueryRow("SELECT display_tag FROM tag_mappings WHERE original_tag = ?", original)
	var display string
	if err := row.Scan(&display); err != nil {
		if err == sql.ErrNoRows {
			return original, nil // Default to original if no mapping exists
		}
		return "", err
	}
	return display, nil
}

func (db *DB) SetTagMapping(original, display string) error {
	_, err := db.conn.Exec(`
		INSERT INTO tag_mappings (original_tag, display_tag) VALUES (?, ?)
		ON CONFLICT(original_tag) DO UPDATE SET display_tag = excluded.display_tag;`,
		original, display)
	return err
}

func (db *DB) GetAllTagMappings() (map[string]string, error) {
	rows, err := db.conn.Query("SELECT original_tag, display_tag FROM tag_mappings")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	mappings := make(map[string]string)
	for rows.Next() {
		var orig, disp string
		if err := rows.Scan(&orig, &disp); err != nil {
			return nil, err
		}
		mappings[orig] = disp
	}
	return mappings, nil
}

// ReplaceTagMappings replaces all tag mappings atomically so deletions sync from the panel.
func (db *DB) ReplaceTagMappings(mappings map[string]string) error {
	tx, err := db.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec("DELETE FROM tag_mappings"); err != nil {
		return err
	}
	for orig, disp := range mappings {
		if _, err := tx.Exec("INSERT INTO tag_mappings (original_tag, display_tag) VALUES (?, ?)", orig, disp); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// User List
func (db *DB) GetAllUsers() ([]User, error) {
	rows, err := db.conn.Query("SELECT telegram_id, user_id, created_at FROM users")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.TelegramID, &u.UserID, &u.CreatedAt); err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, nil
}

func (db *DB) GetUserByBackendID(userID int64) (*User, error) {
	row := db.conn.QueryRow("SELECT telegram_id, user_id, created_at FROM users WHERE user_id = ?", userID)
	var u User
	if err := row.Scan(&u.TelegramID, &u.UserID, &u.CreatedAt); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &u, nil
}

// Staff Management
func (db *DB) AddStaff(telegramID int64, displayName string) error {
	_, err := db.conn.Exec(`
		INSERT INTO bot_staff (telegram_id, display_name, added_at)
		VALUES (?, ?, ?)
		ON CONFLICT(telegram_id) DO UPDATE SET display_name = excluded.display_name;`,
		telegramID, displayName, time.Now().Unix())
	return err
}

func (db *DB) RemoveStaff(telegramID int64) error {
	_, err := db.conn.Exec("DELETE FROM bot_staff WHERE telegram_id = ?", telegramID)
	return err
}

func (db *DB) GetStaffList() ([]Staff, error) {
	rows, err := db.conn.Query("SELECT telegram_id, display_name, added_at FROM bot_staff ORDER BY added_at ASC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []Staff
	for rows.Next() {
		var s Staff
		if err := rows.Scan(&s.TelegramID, &s.DisplayName, &s.AddedAt); err != nil {
			return nil, err
		}
		list = append(list, s)
	}
	return list, nil
}

func (db *DB) IsStaff(telegramID int64) (bool, error) {
	row := db.conn.QueryRow("SELECT COUNT(1) FROM bot_staff WHERE telegram_id = ?", telegramID)
	var count int
	if err := row.Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// ReplaceStaff replaces all staff entries atomically so removals in the panel sync cleanly.
func (db *DB) ReplaceStaff(staffList []Staff) error {
	tx, err := db.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec("DELETE FROM bot_staff"); err != nil {
		return err
	}
	for _, s := range staffList {
		if _, err := tx.Exec(
			"INSERT INTO bot_staff (telegram_id, display_name, added_at) VALUES (?, ?, ?)",
			s.TelegramID, s.DisplayName, s.AddedAt,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Recharge Notification Tracking
func (db *DB) IsRechargeNotified(orderID int64, status string) (bool, error) {
	row := db.conn.QueryRow("SELECT status FROM recharge_notified WHERE order_id = ?", orderID)
	var st string
	if err := row.Scan(&st); err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		return false, err
	}
	return st == status, nil
}

func (db *DB) SaveRechargeNotified(orderID int64, status string) error {
	_, err := db.conn.Exec(`
		INSERT INTO recharge_notified (order_id, status, notified_at)
		VALUES (?, ?, ?)
		ON CONFLICT(order_id) DO UPDATE SET status = excluded.status, notified_at = excluded.notified_at;`,
		orderID, status, time.Now().Unix())
	return err
}

// Reminder Tracking
func (db *DB) IsReminderSent(subID int64, threshold string) (bool, error) {
	row := db.conn.QueryRow("SELECT COUNT(1) FROM reminder_sent WHERE sub_id = ? AND threshold = ?", subID, threshold)
	var count int
	if err := row.Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

func (db *DB) SaveReminderSent(subID int64, threshold string) error {
	_, err := db.conn.Exec(`
		INSERT INTO reminder_sent (sub_id, threshold, sent_at)
		VALUES (?, ?, ?)
		ON CONFLICT(sub_id, threshold) DO UPDATE SET sent_at = excluded.sent_at;`,
		subID, threshold, time.Now().Unix())
	return err
}

