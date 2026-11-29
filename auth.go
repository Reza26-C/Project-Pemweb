package main

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ===== Modul A: pengguna, sesi, peran, audit log =====

const (
	peranPengurus = "PENGURUS"
	peranPengawas = "PENGAWAS"
	namaCookie    = "sesi_koperasi"
	iterasiHash   = 600000
	maksGagalLogin = 5
	jendelaLogin   = 5 * time.Minute
)

// sesiTimeout: sesi berakhir bila tidak ada aktivitas selama ini (bisa diubah lewat SESI_MENIT di .env)
var sesiTimeout = 30 * time.Minute

var ErrUsernameDuplikat = errors.New("Username sudah dipakai")

type ctxKey string

const kunciPengguna ctxKey = "pengguna"

type catatanGagalLogin struct {
	jumlah   int
	terakhir time.Time
}

var (
	muLogin    sync.Mutex
	gagalMasuk = map[string]catatanGagalLogin{}
)

type Pengguna struct {
	ID        int
	Username  string
	Nama      string
	Peran     string
	Aktif     bool
	CreatedAt time.Time
}

// Pengurus dipanggil dari template untuk menampilkan tombol aksi tulis.
func (p *Pengguna) Pengurus() bool {
	return p != nil && p.Peran == peranPengurus
}

type LoginForm struct {
	Username string
	Pesan    string
}

// PenggunaForm dipakai untuk form tambah pengguna dan form reset kata sandi.
type PenggunaForm struct {
	Judul    string
	Action   string
	Pesan    string
	Pengguna Pengguna
}

type AuditLog struct {
	ID         int
	Waktu      time.Time
	Username   string
	Aksi       string
	Tabel      string
	RekamanID  int
	Sebelum    string
	Sesudah    string
	Keterangan string
}

type HalamanAudit struct {
	Daftar        []AuditLog
	Tabel         string
	Total         int
	Halaman       int
	JumlahHalaman int
	LinkPrev      template.URL
	LinkNext      template.URL
}

// executor dipenuhi oleh *sql.DB maupun *sql.Tx, sehingga fungsi data bisa dipakai
// di dalam maupun di luar transaksi.
type executor interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// ===== Pembatasan percobaan login =====

func kunciPercobaanLogin(r *http.Request, username string) string {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	return ip + "|" + strings.ToLower(username)
}

func bolehLogin(kunci string) bool {
	muLogin.Lock()
	defer muLogin.Unlock()

	c, ok := gagalMasuk[kunci]
	if !ok {
		return true
	}
	if time.Since(c.terakhir) > jendelaLogin {
		delete(gagalMasuk, kunci)
		return true
	}
	return c.jumlah < maksGagalLogin
}

func catatGagalLogin(kunci string) {
	muLogin.Lock()
	defer muLogin.Unlock()

	now := time.Now()
	if len(gagalMasuk) > 1000 {
		for k, v := range gagalMasuk {
			if now.Sub(v.terakhir) > jendelaLogin {
				delete(gagalMasuk, k)
			}
		}
	}
	c, ok := gagalMasuk[kunci]
	if !ok || now.Sub(c.terakhir) > jendelaLogin {
		gagalMasuk[kunci] = catatanGagalLogin{jumlah: 1, terakhir: now}
		return
	}
	c.jumlah++
	c.terakhir = now
	gagalMasuk[kunci] = c
}

func resetGagalLogin(kunci string) {
	muLogin.Lock()
	defer muLogin.Unlock()
	delete(gagalMasuk, kunci)
}

// ===== Kata sandi dan token =====

// hashPassword menghasilkan "pbkdf2$iterasi$salt$hash" (PBKDF2-SHA256 dari standard library).
func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	kunci, err := pbkdf2.Key(sha256.New, password, salt, iterasiHash, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2$%d$%s$%s", iterasiHash, hex.EncodeToString(salt), hex.EncodeToString(kunci)), nil
}

// hashPalsu dipakai agar waktu proses sama saat username tidak ditemukan.
var hashPalsu, _ = hashPassword("kata-sandi-palsu")

func cocokPassword(password, tersimpan string) bool {
	bagian := strings.Split(tersimpan, "$")
	if len(bagian) != 4 || bagian[0] != "pbkdf2" {
		return false
	}
	iterasi, err := strconv.Atoi(bagian[1])
	if err != nil {
		return false
	}
	salt, err := hex.DecodeString(bagian[2])
	if err != nil {
		return false
	}
	asli, err := hex.DecodeString(bagian[3])
	if err != nil {
		return false
	}
	kunci, err := pbkdf2.Key(sha256.New, password, salt, iterasi, len(asli))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(kunci, asli) == 1
}

func buatToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// hashToken: yang disimpan di tabel sesi hanya hash-nya, token asli hanya ada di cookie.
func hashToken(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// buatPenggunaAwal membuat PENGURUS pertama dari .env bila tabel pengguna masih kosong.
func buatPenggunaAwal(ctx context.Context, db *sql.DB) error {
	var n int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM pengguna").Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}

	username := os.Getenv("ADMIN_USERNAME")
	if username == "" {
		username = "admin"
	}
	password := os.Getenv("ADMIN_PASSWORD")
	if len(password) < 8 {
		return errors.New("belum ada pengguna: isi ADMIN_PASSWORD (minimal 8 karakter) di .env")
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx,
		"INSERT INTO pengguna (username, nama, password_hash, peran, aktif, created_at) VALUES (?, 'Administrator', ?, ?, 1, ?)",
		username, hash, peranPengurus, time.Now(),
	)
	if err != nil {
		return err
	}
	log.Println("pengguna awal dibuat:", username)
	return nil
}

// ===== Sesi =====

func buatSesi(ctx context.Context, db *sql.DB, penggunaID int) (string, error) {
	token, err := buatToken()
	if err != nil {
		return "", err
	}
	now := time.Now()
	// sekalian bersihkan sesi yang sudah kedaluwarsa
	if _, err := db.ExecContext(ctx, "DELETE FROM sesi WHERE terakhir_aktif < ?", now.Add(-sesiTimeout)); err != nil {
		return "", err
	}
	_, err = db.ExecContext(ctx,
		"INSERT INTO sesi (token, pengguna_id, terakhir_aktif, created_at) VALUES (?, ?, ?, ?)",
		hashToken(token), penggunaID, now, now,
	)
	return token, err
}

func hapusSesi(ctx context.Context, db *sql.DB, token string) error {
	_, err := db.ExecContext(ctx, "DELETE FROM sesi WHERE token = ?", hashToken(token))
	return err
}

// ambilPenggunaSesi mengembalikan sql.ErrNoRows bila sesi tidak ada, habis, atau akunnya nonaktif.
// Setiap request yang valid memperpanjang sesi (timeout dihitung dari aktivitas terakhir).
func ambilPenggunaSesi(ctx context.Context, db *sql.DB, token string) (*Pengguna, error) {
	var p Pengguna
	var terakhir time.Time
	err := db.QueryRowContext(ctx, `SELECT p.id, p.username, p.nama, p.peran, p.aktif, p.created_at, s.terakhir_aktif
		FROM sesi s JOIN pengguna p ON p.id = s.pengguna_id
		WHERE s.token = ?`, hashToken(token)).Scan(&p.ID, &p.Username, &p.Nama, &p.Peran, &p.Aktif, &p.CreatedAt, &terakhir)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	if !p.Aktif || now.Sub(terakhir) > sesiTimeout {
		if err := hapusSesi(ctx, db, token); err != nil {
			return nil, err
		}
		return nil, sql.ErrNoRows
	}
	if _, err := db.ExecContext(ctx, "UPDATE sesi SET terakhir_aktif = ? WHERE token = ?", now, hashToken(token)); err != nil {
		return nil, err
	}
	return &p, nil
}

func pasangCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     namaCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   os.Getenv("COOKIE_SECURE") == "true",
	})
}

func hapusCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: namaCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
}

func penggunaDariRequest(r *http.Request) *Pengguna {
	p, _ := r.Context().Value(kunciPengguna).(*Pengguna)
	return p
}

// wajibLogin membungkus handler: tanpa sesi yang valid, pengguna dialihkan ke /login.
func wajibLogin(db *sql.DB, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(namaCookie)
		if err != nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		p, err := ambilPenggunaSesi(r.Context(), db, c.Value)
		if errors.Is(err, sql.ErrNoRows) {
			hapusCookie(w)
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if err != nil {
			handleError(w, err)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), kunciPengguna, p)))
	}
}

// wajibPengurus: seperti wajibLogin, tetapi PENGAWAS (hanya lihat) ditolak.
func wajibPengurus(db *sql.DB, next http.HandlerFunc) http.HandlerFunc {
	return wajibLogin(db, func(w http.ResponseWriter, r *http.Request) {
		if !penggunaDariRequest(r).Pengurus() {
			http.Error(w, "Hanya pengurus yang boleh melakukan aksi ini", http.StatusForbidden)
			return
		}
		next(w, r)
	})
}

// ===== Login dan logout =====

func loginFormHandler(w http.ResponseWriter, r *http.Request) {
	render(w, r, tplLogin, LoginForm{})
}

func gagalLoginStatus(w http.ResponseWriter, r *http.Request, status int, username, pesan string) {
	w.WriteHeader(status)
	render(w, r, tplLogin, LoginForm{Username: username, Pesan: pesan})
}

func loginProsesHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		username := strings.TrimSpace(r.PostFormValue("username"))
		password := r.PostFormValue("password")
		kunci := kunciPercobaanLogin(r, username)

		if !bolehLogin(kunci) {
			gagalLoginStatus(w, r, http.StatusTooManyRequests, username, "Terlalu banyak percobaan login gagal. Coba lagi dalam 5 menit.")
			return
		}

		p, hash, err := cariPenggunaLogin(r.Context(), db, username)
		if errors.Is(err, sql.ErrNoRows) {
			cocokPassword(password, hashPalsu) // samakan waktu proses agar username tidak bisa ditebak
			catatGagalLogin(kunci)
			gagalLoginStatus(w, r, http.StatusUnauthorized, username, "Username atau kata sandi salah")
			return
		}
		if err != nil {
			handleError(w, err)
			return
		}
		if !cocokPassword(password, hash) {
			catatGagalLogin(kunci)
			gagalLoginStatus(w, r, http.StatusUnauthorized, username, "Username atau kata sandi salah")
			return
		}
		if !p.Aktif {
			gagalLoginStatus(w, r, http.StatusUnauthorized, username, "Akun dinonaktifkan, hubungi pengurus")
			return
		}

		resetGagalLogin(kunci)

		if err := catatAudit(r.Context(), db, &p, "LOGIN", "pengguna", p.ID, nil, nil, ""); err != nil {
			handleError(w, err)
			return
		}
		token, err := buatSesi(r.Context(), db, p.ID)
		if err != nil {
			handleError(w, err)
			return
		}
		pasangCookie(w, token)
		http.Redirect(w, r, "/", http.StatusSeeOther)
	}
}

func logoutHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(namaCookie); err == nil {
			if err := hapusSesi(r.Context(), db, c.Value); err != nil {
				handleError(w, err)
				return
			}
		}
		hapusCookie(w)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	}
}

func cariPenggunaLogin(ctx context.Context, db *sql.DB, username string) (Pengguna, string, error) {
	var p Pengguna
	var hash string
	err := db.QueryRowContext(ctx,
		"SELECT id, username, nama, peran, aktif, created_at, password_hash FROM pengguna WHERE username = ?", username,
	).Scan(&p.ID, &p.Username, &p.Nama, &p.Peran, &p.Aktif, &p.CreatedAt, &hash)
	return p, hash, err
}

// ===== Audit log =====

// catatAudit menulis satu baris audit_log. Panggil dengan tx yang sama dengan perubahan datanya,
// supaya perubahan dan jejaknya berhasil atau gagal bersama. sebelum/sesudah boleh nil.
func catatAudit(ctx context.Context, q executor, pelaku *Pengguna, aksi, tabel string, rekamanID int, sebelum, sesudah any, keterangan string) error {
	var js, jd any // tetap nil (NULL di database) bila tidak ada isinya
	if sebelum != nil {
		b, err := json.Marshal(sebelum)
		if err != nil {
			return err
		}
		js = string(b)
	}
	if sesudah != nil {
		b, err := json.Marshal(sesudah)
		if err != nil {
			return err
		}
		jd = string(b)
	}
	_, err := q.ExecContext(ctx,
		"INSERT INTO audit_log (waktu, pengguna_id, username, aksi, tabel, rekaman_id, sebelum, sesudah, keterangan) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
		time.Now(), pelaku.ID, pelaku.Username, aksi, tabel, rekamanID, js, jd, keterangan,
	)
	return err
}

func auditHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h, err := ambilAuditLog(r.Context(), db, r.URL.Query().Get("tabel"), nomorHalaman(r))
		if err != nil {
			handleError(w, err)
			return
		}
		render(w, r, tplAudit, h)
	}
}

func ambilAuditLog(ctx context.Context, db *sql.DB, tabel string, halaman int) (HalamanAudit, error) {
	h := HalamanAudit{Tabel: tabel}

	where := ""
	var args []any
	if tabel != "" {
		where = "WHERE tabel = ?"
		args = append(args, tabel)
	}
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_log "+where, args...).Scan(&h.Total); err != nil {
		return h, err
	}
	h.JumlahHalaman, h.Halaman = hitungHalaman(h.Total, halaman)
	args = append(args, perHalaman, (h.Halaman-1)*perHalaman)

	rows, err := db.QueryContext(ctx, `SELECT id, waktu, username, aksi, tabel, rekaman_id,
		COALESCE(CAST(sebelum AS CHAR), ''), COALESCE(CAST(sesudah AS CHAR), ''), keterangan
		FROM audit_log `+where+` ORDER BY id DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return h, err
	}
	defer rows.Close()

	for rows.Next() {
		var a AuditLog
		if err := rows.Scan(&a.ID, &a.Waktu, &a.Username, &a.Aksi, &a.Tabel, &a.RekamanID, &a.Sebelum, &a.Sesudah, &a.Keterangan); err != nil {
			return h, err
		}
		h.Daftar = append(h.Daftar, a)
	}
	if err := rows.Err(); err != nil {
		return h, err
	}

	filter := url.Values{}
	if tabel != "" {
		filter.Set("tabel", tabel)
	}
	if h.Halaman > 1 {
		h.LinkPrev = linkHalaman("/audit", filter, h.Halaman-1)
	}
	if h.Halaman < h.JumlahHalaman {
		h.LinkNext = linkHalaman("/audit", filter, h.Halaman+1)
	}
	return h, nil
}

// ===== Kelola pengguna (khusus PENGURUS) =====

func penggunaHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		daftar, err := ambilSemuaPengguna(r.Context(), db)
		if err != nil {
			handleError(w, err)
			return
		}
		render(w, r, tplPengguna, daftar)
	}
}

func penggunaFormHandler(w http.ResponseWriter, r *http.Request) {
	render(w, r, tplPenggunaForm, PenggunaForm{
		Judul:    "Form Tambah Pengguna",
		Action:   "/pengguna",
		Pengguna: Pengguna{Peran: peranPengawas},
	})
}

func penggunaSimpanHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := Pengguna{
			Username: strings.TrimSpace(r.PostFormValue("username")),
			Nama:     strings.TrimSpace(r.PostFormValue("nama")),
			Peran:    r.PostFormValue("peran"),
		}
		password := r.PostFormValue("password")

		form := PenggunaForm{Judul: "Form Tambah Pengguna", Action: "/pengguna", Pengguna: p}
		if pesan := validasiPengguna(p, password); pesan != "" {
			form.Pesan = pesan
			w.WriteHeader(http.StatusBadRequest)
			render(w, r, tplPenggunaForm, form)
			return
		}

		_, err := simpanPengguna(r.Context(), db, penggunaDariRequest(r), p, password)
		if errors.Is(err, ErrUsernameDuplikat) {
			form.Pesan = err.Error()
			w.WriteHeader(http.StatusConflict)
			render(w, r, tplPenggunaForm, form)
			return
		}
		if err != nil {
			handleError(w, err)
			return
		}
		http.Redirect(w, r, "/pengguna", http.StatusSeeOther)
	}
}

func penggunaStatusHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		pelaku := penggunaDariRequest(r)
		aktif := r.PostFormValue("aktif") == "1"
		if id == pelaku.ID && !aktif {
			http.Error(w, "Anda tidak dapat menonaktifkan akun sendiri", http.StatusBadRequest)
			return
		}

		if err := ubahStatusPengguna(r.Context(), db, pelaku, id, aktif); err != nil {
			handleError(w, err)
			return
		}
		http.Redirect(w, r, "/pengguna", http.StatusSeeOther)
	}
}

func penggunaResetFormHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		p, err := getPenggunaById(r.Context(), db, id)
		if err != nil {
			handleError(w, err)
			return
		}
		render(w, r, tplPenggunaReset, PenggunaForm{
			Judul:    "Reset Kata Sandi",
			Action:   fmt.Sprintf("/pengguna/%d/reset", id),
			Pengguna: p,
		})
	}
}

func penggunaResetHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		p, err := getPenggunaById(r.Context(), db, id)
		if err != nil {
			handleError(w, err)
			return
		}

		password := r.PostFormValue("password")
		if len(password) < 8 {
			w.WriteHeader(http.StatusBadRequest)
			render(w, r, tplPenggunaReset, PenggunaForm{
				Judul:    "Reset Kata Sandi",
				Action:   fmt.Sprintf("/pengguna/%d/reset", id),
				Pesan:    "Kata sandi minimal 8 karakter",
				Pengguna: p,
			})
			return
		}

		if err := resetPassword(r.Context(), db, penggunaDariRequest(r), id, password); err != nil {
			handleError(w, err)
			return
		}
		http.Redirect(w, r, "/pengguna", http.StatusSeeOther)
	}
}

func validasiPengguna(p Pengguna, password string) string {
	if len(p.Username) < 3 || len(p.Username) > 50 || strings.ContainsAny(p.Username, " \t") {
		return "Username harus 3-50 karakter dan tanpa spasi"
	}
	if p.Nama == "" {
		return "Nama wajib diisi"
	}
	if p.Peran != peranPengurus && p.Peran != peranPengawas {
		return "Peran harus PENGURUS atau PENGAWAS"
	}
	if len(password) < 8 {
		return "Kata sandi minimal 8 karakter"
	}
	return ""
}

func ambilSemuaPengguna(ctx context.Context, db *sql.DB) ([]Pengguna, error) {
	rows, err := db.QueryContext(ctx, "SELECT id, username, nama, peran, aktif, created_at FROM pengguna ORDER BY username")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var daftar []Pengguna
	for rows.Next() {
		var p Pengguna
		if err := rows.Scan(&p.ID, &p.Username, &p.Nama, &p.Peran, &p.Aktif, &p.CreatedAt); err != nil {
			return nil, err
		}
		daftar = append(daftar, p)
	}
	return daftar, rows.Err()
}

func getPenggunaById(ctx context.Context, q executor, id int) (Pengguna, error) {
	var p Pengguna
	err := q.QueryRowContext(ctx,
		"SELECT id, username, nama, peran, aktif, created_at FROM pengguna WHERE id = ?", id,
	).Scan(&p.ID, &p.Username, &p.Nama, &p.Peran, &p.Aktif, &p.CreatedAt)
	return p, err
}

func simpanPengguna(ctx context.Context, db *sql.DB, pelaku *Pengguna, p Pengguna, password string) (int, error) {
	hash, err := hashPassword(password)
	if err != nil {
		return 0, err
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx,
		"INSERT INTO pengguna (username, nama, password_hash, peran, aktif, created_at) VALUES (?, ?, ?, ?, 1, ?)",
		p.Username, p.Nama, hash, p.Peran, time.Now(),
	)
	if err != nil {
		if isDuplikat(err) {
			return 0, ErrUsernameDuplikat
		}
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	p.ID = int(id)
	p.Aktif = true

	if err := catatAudit(ctx, tx, pelaku, "TAMBAH", "pengguna", p.ID, nil, p, ""); err != nil {
		return 0, err
	}
	return p.ID, tx.Commit()
}

// ubahStatusPengguna mengaktifkan/menonaktifkan akun. Menonaktifkan juga mengakhiri semua sesinya.
func ubahStatusPengguna(ctx context.Context, db *sql.DB, pelaku *Pengguna, id int, aktif bool) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	sebelum, err := getPenggunaById(ctx, tx, id)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE pengguna SET aktif = ? WHERE id = ?", aktif, id); err != nil {
		return err
	}
	if !aktif {
		if _, err := tx.ExecContext(ctx, "DELETE FROM sesi WHERE pengguna_id = ?", id); err != nil {
			return err
		}
	}

	sesudah := sebelum
	sesudah.Aktif = aktif
	if err := catatAudit(ctx, tx, pelaku, "UBAH", "pengguna", id, sebelum, sesudah, "ubah status aktif"); err != nil {
		return err
	}
	return tx.Commit()
}

// resetPassword mengganti kata sandi dan mengakhiri semua sesi pengguna tersebut.
func resetPassword(ctx context.Context, db *sql.DB, pelaku *Pengguna, id int, password string) error {
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := getPenggunaById(ctx, tx, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE pengguna SET password_hash = ? WHERE id = ?", hash, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sesi WHERE pengguna_id = ?", id); err != nil {
		return err
	}
	// kata sandi tidak ditulis ke audit log, hanya fakta bahwa direset
	if err := catatAudit(ctx, tx, pelaku, "UBAH", "pengguna", id, nil, nil, "reset kata sandi"); err != nil {
		return err
	}
	return tx.Commit()
}
