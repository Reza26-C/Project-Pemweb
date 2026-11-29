package main

import (
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ===== Modul B: data anggota =====

// simpanan pokok sekali bayar default (BR-01)
const simpananPokok int64 = 500000

var ErrNIKDuplikat = errors.New("NIK karyawan sudah terdaftar")
var ErrPinjamanAktif = errors.New("Anggota masih memiliki pinjaman berjalan, tidak dapat diubah menjadi KELUAR")

type Anggota struct {
	ID            int
	Nomor         string
	Nama          string
	NIK           string
	Departemen    string
	Kontak        string
	TanggalDaftar time.Time
	Status        string
}

// AnggotaRingkas adalah satu baris pada daftar anggota.
type AnggotaRingkas struct {
	Anggota
	TotalSimpanan  int64
	PokokLengkap   bool
	StatusPinjaman string // lancar, menunggak, atau tidak ada
}

type FilterAnggota struct {
	Q          string
	Status     string
	Departemen string
	Urut       string
	Arah       string
	Halaman    int
}

type HalamanAnggota struct {
	Daftar        []AnggotaRingkas
	Filter        FilterAnggota
	Departemen    []string
	Total         int
	Halaman       int
	JumlahHalaman int
	LinkPrev      template.URL
	LinkNext      template.URL
}

type AnggotaForm struct {
	Judul   string
	Action  string
	Pesan   string
	Anggota Anggota
	Baru    bool
	Pokok   bool
}

type MutasiSimpanan struct {
	ID          int
	Tanggal     time.Time
	NomorBukti  string
	Jenis       string
	Arah        string
	Periode     string
	Jumlah      int64
	Keterangan  string
	Status      string
	AlasanBatal string
	Saldo       int64
}

type RiwayatPinjaman struct {
	ID               int
	NoPinjaman       string
	TanggalPengajuan time.Time
	Jumlah           int64
	Tenor            int
	Status           string
}

type DetailAnggota struct {
	Anggota        Anggota
	PokokLengkap   bool
	StatusPinjaman string
	Pokok          int64
	Wajib          int64
	Sukarela       int64
	Total          int64
	Buku           []MutasiSimpanan
	Pinjaman       []RiwayatPinjaman
	Pesan          string
}

// Potongan SQL yang dipakai bersama oleh daftar dan detail anggota. Alias tabel anggota harus "a".
const sqlTotalSimpanan = `COALESCE((SELECT SUM(CASE s.arah WHEN 'SETOR' THEN s.jumlah ELSE -s.jumlah END)
	FROM simpanan s WHERE s.anggota_id = a.id AND s.status = 'VALID'), 0)`

const sqlPokokLengkap = `EXISTS (SELECT 1 FROM simpanan s WHERE s.anggota_id = a.id AND s.jenis = 'POKOK' AND s.status = 'VALID')`

// sqlStatusPinjaman memakai satu placeholder (?) berisi tanggal hari ini.
// Menunggak = ada angsuran pinjaman aktif yang lewat jatuh tempo dan belum lunas (BR-35).
const sqlStatusPinjaman = `CASE
	WHEN EXISTS (SELECT 1 FROM jadwal_angsuran g JOIN pinjaman p ON p.id = g.pinjaman_id
		WHERE p.anggota_id = a.id AND p.status = 'AKTIF' AND g.tanggal_jatuh_tempo < ? AND g.status IN ('BELUM_BAYAR', 'SEBAGIAN')) THEN 'menunggak'
	WHEN EXISTS (SELECT 1 FROM pinjaman p WHERE p.anggota_id = a.id AND p.status = 'AKTIF') THEN 'lancar'
	ELSE 'tidak ada'
END`

func hariIni() string {
	return time.Now().In(wib).Format("2006-01-02")
}

func tanggalHariIniWIB() time.Time {
	n := time.Now().In(wib)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, wib)
}

// parseTanggal menerima YYYY-MM-DD (input date) dan DD/MM/YYYY (ekspor spreadsheet).
func parseTanggal(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2006-01-02", "02/01/2006", "2/1/2006"} {
		if t, err := time.ParseInLocation(layout, s, wib); err == nil {
			return t, nil
		}
	}
	return time.Time{}, errors.New("tanggal tidak valid")
}

func validasiAnggota(a Anggota) string {
	if a.Nama == "" || a.NIK == "" || a.Departemen == "" {
		return "Nama, NIK karyawan, dan departemen wajib diisi"
	}
	if len(a.NIK) > 30 {
		return "NIK karyawan maksimal 30 karakter"
	}
	return ""
}

// ===== Daftar anggota =====

func anggotaHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		f := FilterAnggota{
			Q:          strings.TrimSpace(q.Get("q")),
			Status:     q.Get("status"),
			Departemen: q.Get("departemen"),
			Urut:       q.Get("urut"),
			Arah:       q.Get("arah"),
			Halaman:    nomorHalaman(r),
		}

		h, err := ambilDaftarAnggota(r.Context(), db, f)
		if err != nil {
			handleError(w, err)
			return
		}
		render(w, r, tplAnggota, h)
	}
}

func ambilDaftarAnggota(ctx context.Context, db *sql.DB, f FilterAnggota) (HalamanAnggota, error) {
	h := HalamanAnggota{Filter: f}

	where := "WHERE 1 = 1"
	var args []any
	if f.Q != "" {
		where += " AND (a.nama LIKE ? OR a.nomor_anggota LIKE ? OR a.nik LIKE ?)"
		cari := "%" + f.Q + "%"
		args = append(args, cari, cari, cari)
	}
	if f.Status == "AKTIF" || f.Status == "KELUAR" {
		where += " AND a.status = ?"
		args = append(args, f.Status)
	}
	if f.Departemen != "" {
		where += " AND a.departemen = ?"
		args = append(args, f.Departemen)
	}

	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM anggota a "+where, args...).Scan(&h.Total); err != nil {
		return h, err
	}
	h.JumlahHalaman, h.Halaman = hitungHalaman(h.Total, f.Halaman)

	// kolom urut dipilih dari daftar tetap, tidak pernah dari input langsung
	kolom := map[string]string{
		"nomor":      "a.nomor_anggota",
		"nama":       "a.nama",
		"departemen": "a.departemen",
		"tanggal":    "a.tanggal_daftar",
		"total":      "total_simpanan",
	}
	urut, ok := kolom[f.Urut]
	if !ok {
		urut = "a.nomor_anggota"
	}
	arah := "ASC"
	if f.Arah == "desc" {
		arah = "DESC"
	}

	query := `SELECT a.id, COALESCE(a.nomor_anggota, ''), a.nama, a.nik, a.departemen, COALESCE(a.kontak, ''), a.tanggal_daftar, a.status,
		` + sqlTotalSimpanan + ` AS total_simpanan,
		` + sqlPokokLengkap + ` AS pokok_lengkap,
		` + sqlStatusPinjaman + ` AS status_pinjaman
		FROM anggota a ` + where + ` ORDER BY ` + urut + ` ` + arah + `, a.id LIMIT ? OFFSET ?`

	// urutan argumen mengikuti urutan ? di query: tanggal (SELECT), filter (WHERE), lalu paging
	argsDaftar := []any{hariIni()}
	argsDaftar = append(argsDaftar, args...)
	argsDaftar = append(argsDaftar, perHalaman, (h.Halaman-1)*perHalaman)

	rows, err := db.QueryContext(ctx, query, argsDaftar...)
	if err != nil {
		return h, err
	}
	defer rows.Close()

	for rows.Next() {
		var a AnggotaRingkas
		err := rows.Scan(&a.ID, &a.Nomor, &a.Nama, &a.NIK, &a.Departemen, &a.Kontak, &a.TanggalDaftar, &a.Status,
			&a.TotalSimpanan, &a.PokokLengkap, &a.StatusPinjaman)
		if err != nil {
			return h, err
		}
		h.Daftar = append(h.Daftar, a)
	}
	if err := rows.Err(); err != nil {
		return h, err
	}

	// daftar departemen untuk dropdown filter
	rowsDep, err := db.QueryContext(ctx, "SELECT DISTINCT departemen FROM anggota ORDER BY departemen")
	if err != nil {
		return h, err
	}
	defer rowsDep.Close()
	for rowsDep.Next() {
		var d string
		if err := rowsDep.Scan(&d); err != nil {
			return h, err
		}
		h.Departemen = append(h.Departemen, d)
	}
	if err := rowsDep.Err(); err != nil {
		return h, err
	}

	// link paging membawa filter yang sedang aktif
	filter := url.Values{}
	if f.Q != "" {
		filter.Set("q", f.Q)
	}
	if f.Status != "" {
		filter.Set("status", f.Status)
	}
	if f.Departemen != "" {
		filter.Set("departemen", f.Departemen)
	}
	if f.Urut != "" {
		filter.Set("urut", f.Urut)
	}
	if f.Arah != "" {
		filter.Set("arah", f.Arah)
	}
	if h.Halaman > 1 {
		h.LinkPrev = linkHalaman("/anggota", filter, h.Halaman-1)
	}
	if h.Halaman < h.JumlahHalaman {
		h.LinkNext = linkHalaman("/anggota", filter, h.Halaman+1)
	}
	return h, nil
}

// ===== Tambah anggota =====

func anggotaFormHandler(w http.ResponseWriter, r *http.Request) {
	render(w, r, tplAnggotaForm, AnggotaForm{
		Judul:   "Form Tambah Anggota",
		Action:  "/anggota",
		Anggota: Anggota{TanggalDaftar: time.Now().In(wib)},
		Baru:    true,
		Pokok:   true,
	})
}

// bacaFormAnggota membaca isian form; tanggal daftar hanya dibaca bila ada (form edit tidak mengirimnya).
func bacaFormAnggota(r *http.Request) (Anggota, error) {
	a := Anggota{
		Nama:       strings.TrimSpace(r.PostFormValue("nama")),
		NIK:        strings.TrimSpace(r.PostFormValue("nik")),
		Departemen: strings.TrimSpace(r.PostFormValue("departemen")),
		Kontak:     strings.TrimSpace(r.PostFormValue("kontak")),
	}
	if s := r.PostFormValue("tanggal_daftar"); s != "" {
		t, err := parseTanggal(s)
		if err != nil {
			return a, errors.New("Tanggal daftar tidak valid")
		}
		a.TanggalDaftar = t
	}
	return a, nil
}

func anggotaSimpanHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a, errTanggal := bacaFormAnggota(r)
		pokok := r.PostFormValue("pokok") == "1"

		form := AnggotaForm{Judul: "Form Tambah Anggota", Action: "/anggota", Anggota: a, Baru: true, Pokok: pokok}
		if errTanggal != nil || a.TanggalDaftar.IsZero() {
			form.Pesan = "Tanggal daftar wajib diisi dengan benar"
			w.WriteHeader(http.StatusBadRequest)
			render(w, r, tplAnggotaForm, form)
			return
		}
		if pesan := validasiAnggota(a); pesan != "" {
			form.Pesan = pesan
			w.WriteHeader(http.StatusBadRequest)
			render(w, r, tplAnggotaForm, form)
			return
		}

		id, err := simpanAnggota(r.Context(), db, penggunaDariRequest(r), a, pokok)
		if errors.Is(err, ErrNIKDuplikat) {
			form.Pesan = err.Error()
			w.WriteHeader(http.StatusConflict)
			render(w, r, tplAnggotaForm, form)
			return
		}
		if err != nil {
			handleError(w, err)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/anggota/%d", id), http.StatusSeeOther)
	}
}

func simpanAnggota(ctx context.Context, db *sql.DB, pelaku *Pengguna, a Anggota, pokok bool) (int, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	id, err := tambahAnggota(ctx, tx, pelaku, a, pokok, 0, 0)
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// tambahAnggota dipakai oleh form tambah dan impor, selalu di dalam transaksi milik pemanggil.
// Nomor anggota KKS-0001 diambil dari ID baris sehingga aman dari balapan dua pendaftaran
// bersamaan (konsekuensinya: nomor bisa loncat bila ada pendaftaran yang dibatalkan).
func tambahAnggota(ctx context.Context, tx *sql.Tx, pelaku *Pengguna, a Anggota, pokok bool, wajib, sukarela int64) (int, error) {
	res, err := tx.ExecContext(ctx,
		"INSERT INTO anggota (nama, nik, departemen, kontak, tanggal_daftar, status, created_at) VALUES (?, ?, ?, ?, ?, 'AKTIF', ?)",
		a.Nama, a.NIK, a.Departemen, a.Kontak, iso(a.TanggalDaftar), time.Now(),
	)
	if err != nil {
		if isDuplikat(err) {
			return 0, ErrNIKDuplikat
		}
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	a.ID = int(id)
	a.Nomor = fmt.Sprintf("KKS-%04d", a.ID)
	a.Status = "AKTIF"

	if _, err := tx.ExecContext(ctx, "UPDATE anggota SET nomor_anggota = ? WHERE id = ?", a.Nomor, a.ID); err != nil {
		return 0, err
	}
	if err := catatAudit(ctx, tx, pelaku, "TAMBAH", "anggota", a.ID, nil, a, ""); err != nil {
		return 0, err
	}

	if pokok {
		if err := catatSetoranAwal(ctx, tx, pelaku, a, "POKOK", simpananPokok, "Simpanan pokok pendaftaran"); err != nil {
			return 0, err
		}
	}
	if wajib > 0 {
		if err := catatSetoranAwal(ctx, tx, pelaku, a, "WAJIB", wajib, "Saldo awal simpanan wajib"); err != nil {
			return 0, err
		}
	}
	if sukarela > 0 {
		if err := catatSetoranAwal(ctx, tx, pelaku, a, "SUKARELA", sukarela, "Saldo awal simpanan sukarela"); err != nil {
			return 0, err
		}
	}
	return a.ID, nil
}

// catatSetoranAwal mencatat setoran saat pendaftaran/impor dengan format nomor bukti SMP-YYYYMM-NNNN.
func catatSetoranAwal(ctx context.Context, tx *sql.Tx, pelaku *Pengguna, a Anggota, jenis string, jumlah int64, keterangan string) error {
	res, err := tx.ExecContext(ctx,
		"INSERT INTO simpanan (anggota_id, jenis, arah, jumlah, tanggal, keterangan, status, created_at) VALUES (?, ?, 'SETOR', ?, ?, ?, 'VALID', ?)",
		a.ID, jenis, jumlah, iso(a.TanggalDaftar), keterangan, time.Now(),
	)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	nomorBukti := fmt.Sprintf("SMP-%s-%04d", a.TanggalDaftar.Format("200601"), id)
	if _, err := tx.ExecContext(ctx, "UPDATE simpanan SET nomor_bukti = ? WHERE id = ?", nomorBukti, id); err != nil {
		return err
	}
	return catatAudit(ctx, tx, pelaku, "TAMBAH", "simpanan", int(id), nil, map[string]any{
		"nomor_bukti": nomorBukti,
		"anggota_id":  a.ID,
		"jenis":       jenis,
		"jumlah":      jumlah,
	}, keterangan)
}

// ===== Detail anggota =====

func anggotaDetailHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		tampilDetail(w, r, db, id, "", http.StatusOK)
	}
}

func tampilDetail(w http.ResponseWriter, r *http.Request, db *sql.DB, id int, pesan string, kode int) {
	d, err := ambilDetailAnggota(r.Context(), db, id)
	if err != nil {
		handleError(w, err)
		return
	}
	d.Pesan = pesan
	if kode != http.StatusOK {
		w.WriteHeader(kode)
	}
	render(w, r, tplAnggotaDetail, d)
}

func getAnggotaById(ctx context.Context, q executor, id int) (Anggota, error) {
	var a Anggota
	err := q.QueryRowContext(ctx,
		"SELECT id, COALESCE(nomor_anggota, ''), nama, nik, departemen, COALESCE(kontak, ''), tanggal_daftar, status FROM anggota WHERE id = ?", id,
	).Scan(&a.ID, &a.Nomor, &a.Nama, &a.NIK, &a.Departemen, &a.Kontak, &a.TanggalDaftar, &a.Status)
	return a, err
}

func ambilDetailAnggota(ctx context.Context, db *sql.DB, id int) (DetailAnggota, error) {
	var d DetailAnggota

	a, err := getAnggotaById(ctx, db, id)
	if err != nil {
		return d, err
	}
	d.Anggota = a

	err = db.QueryRowContext(ctx,
		"SELECT "+sqlPokokLengkap+", "+sqlStatusPinjaman+" FROM anggota a WHERE a.id = ?", hariIni(), id,
	).Scan(&d.PokokLengkap, &d.StatusPinjaman)
	if err != nil {
		return d, err
	}

	// saldo per jenis simpanan (hanya transaksi VALID)
	rows, err := db.QueryContext(ctx, `SELECT jenis, COALESCE(SUM(CASE arah WHEN 'SETOR' THEN jumlah ELSE -jumlah END), 0)
		FROM simpanan WHERE anggota_id = ? AND status = 'VALID' GROUP BY jenis`, id)
	if err != nil {
		return d, err
	}
	defer rows.Close()
	for rows.Next() {
		var jenis string
		var saldo int64
		if err := rows.Scan(&jenis, &saldo); err != nil {
			return d, err
		}
		switch jenis {
		case "POKOK":
			d.Pokok = saldo
		case "WAJIB":
			d.Wajib = saldo
		case "SUKARELA":
			d.Sukarela = saldo
		}
	}
	if err := rows.Err(); err != nil {
		return d, err
	}
	d.Total = d.Pokok + d.Wajib + d.Sukarela

	// buku simpanan: semua mutasi (yang BATAL tetap tampil), saldo berjalan hanya menghitung yang VALID
	rowsBuku, err := db.QueryContext(ctx, `SELECT id, tanggal, COALESCE(nomor_bukti, ''), jenis, arah, COALESCE(periode, ''), jumlah, keterangan, status, COALESCE(alasan_batal, '')
		FROM simpanan WHERE anggota_id = ? ORDER BY tanggal, id`, id)
	if err != nil {
		return d, err
	}
	defer rowsBuku.Close()
	var saldo int64
	for rowsBuku.Next() {
		var m MutasiSimpanan
		err := rowsBuku.Scan(&m.ID, &m.Tanggal, &m.NomorBukti, &m.Jenis, &m.Arah, &m.Periode, &m.Jumlah, &m.Keterangan, &m.Status, &m.AlasanBatal)
		if err != nil {
			return d, err
		}
		if m.Status == "VALID" {
			if m.Arah == "SETOR" {
				saldo += m.Jumlah
			} else {
				saldo -= m.Jumlah
			}
		}
		m.Saldo = saldo
		d.Buku = append(d.Buku, m)
	}
	if err := rowsBuku.Err(); err != nil {
		return d, err
	}

	rowsPinjaman, err := db.QueryContext(ctx,
		"SELECT id, COALESCE(no_pinjaman, ''), tanggal_pengajuan, jumlah_pinjaman, tenor_bulan, status FROM pinjaman WHERE anggota_id = ? ORDER BY id DESC", id)
	if err != nil {
		return d, err
	}
	defer rowsPinjaman.Close()
	for rowsPinjaman.Next() {
		var p RiwayatPinjaman
		if err := rowsPinjaman.Scan(&p.ID, &p.NoPinjaman, &p.TanggalPengajuan, &p.Jumlah, &p.Tenor, &p.Status); err != nil {
			return d, err
		}
		d.Pinjaman = append(d.Pinjaman, p)
	}
	return d, rowsPinjaman.Err()
}

// ===== Edit profil dan status =====

func anggotaEditFormHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		a, err := getAnggotaById(r.Context(), db, id)
		if err != nil {
			handleError(w, err)
			return
		}
		render(w, r, tplAnggotaForm, AnggotaForm{
			Judul:   "Form Edit Anggota",
			Action:  fmt.Sprintf("/anggota/%d/edit", id),
			Anggota: a,
		})
	}
}

func anggotaUpdateHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		lama, err := getAnggotaById(r.Context(), db, id)
		if err != nil {
			handleError(w, err)
			return
		}

		// nomor anggota dan tanggal daftar tidak bisa diubah (FR-B02), hanya empat field ini
		a, _ := bacaFormAnggota(r)
		a.ID = id
		a.Nomor = lama.Nomor
		a.TanggalDaftar = lama.TanggalDaftar
		a.Status = lama.Status

		form := AnggotaForm{Judul: "Form Edit Anggota", Action: fmt.Sprintf("/anggota/%d/edit", id), Anggota: a}
		if pesan := validasiAnggota(a); pesan != "" {
			form.Pesan = pesan
			w.WriteHeader(http.StatusBadRequest)
			render(w, r, tplAnggotaForm, form)
			return
		}

		err = updateAnggota(r.Context(), db, penggunaDariRequest(r), a)
		if errors.Is(err, ErrNIKDuplikat) {
			form.Pesan = err.Error()
			w.WriteHeader(http.StatusConflict)
			render(w, r, tplAnggotaForm, form)
			return
		}
		if err != nil {
			handleError(w, err)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/anggota/%d", id), http.StatusSeeOther)
	}
}

func updateAnggota(ctx context.Context, db *sql.DB, pelaku *Pengguna, a Anggota) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	sebelum, err := getAnggotaById(ctx, tx, a.ID)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE anggota SET nama = ?, nik = ?, departemen = ?, kontak = ? WHERE id = ?",
		a.Nama, a.NIK, a.Departemen, a.Kontak, a.ID)
	if err != nil {
		if isDuplikat(err) {
			return ErrNIKDuplikat
		}
		return err
	}

	sesudah := sebelum
	sesudah.Nama = a.Nama
	sesudah.NIK = a.NIK
	sesudah.Departemen = a.Departemen
	sesudah.Kontak = a.Kontak
	if err := catatAudit(ctx, tx, pelaku, "UBAH", "anggota", a.ID, sebelum, sesudah, ""); err != nil {
		return err
	}
	return tx.Commit()
}

func anggotaStatusHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		status := r.PostFormValue("status")
		if status != "AKTIF" && status != "KELUAR" {
			http.Error(w, "Status harus AKTIF atau KELUAR", http.StatusBadRequest)
			return
		}

		err = ubahStatusAnggota(r.Context(), db, penggunaDariRequest(r), id, status)
		if errors.Is(err, ErrPinjamanAktif) {
			tampilDetail(w, r, db, id, err.Error(), http.StatusConflict)
			return
		}
		if err != nil {
			handleError(w, err)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/anggota/%d", id), http.StatusSeeOther)
	}
}

func ubahStatusAnggota(ctx context.Context, db *sql.DB, pelaku *Pengguna, id int, status string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	sebelum, err := getAnggotaById(ctx, tx, id)
	if err != nil {
		return err
	}

	if status == "KELUAR" {
		// pinjaman "berjalan" = diajukan, disetujui, atau aktif (belum lunas/ditolak/dibatalkan)
		var n int
		err := tx.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM pinjaman WHERE anggota_id = ? AND status IN ('DIAJUKAN', 'DISETUJUI', 'AKTIF')", id,
		).Scan(&n)
		if err != nil {
			return err
		}
		if n > 0 {
			return ErrPinjamanAktif
		}
	}

	if _, err := tx.ExecContext(ctx, "UPDATE anggota SET status = ? WHERE id = ?", status, id); err != nil {
		return err
	}
	sesudah := sebelum
	sesudah.Status = status
	if err := catatAudit(ctx, tx, pelaku, "UBAH", "anggota", id, sebelum, sesudah, "ubah status keanggotaan"); err != nil {
		return err
	}
	return tx.Commit()
}

// ===== Impor dari spreadsheet (CSV) =====

type BarisImpor struct {
	No       int // nomor baris di berkas (baris 1 = judul kolom)
	Anggota  Anggota
	Pokok    bool
	Wajib    int64
	Sukarela int64
	Galat    []string
}

type HalamanImpor struct {
	Baris    []BarisImpor
	Berkas   string // isi CSV, dikirim ulang lewat hidden field saat konfirmasi
	AdaGalat bool
	Pesan    string
}

func anggotaImporFormHandler(w http.ResponseWriter, r *http.Request) {
	render(w, r, tplAnggotaImpor, HalamanImpor{})
}

func anggotaImporPratinjauHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // maksimal 1 MB
		file, _, err := r.FormFile("berkas")
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			render(w, r, tplAnggotaImpor, HalamanImpor{Pesan: "Pilih berkas CSV (maksimal 1 MB) terlebih dahulu"})
			return
		}
		defer file.Close()

		isi, err := io.ReadAll(file)
		if err != nil {
			handleError(w, err)
			return
		}
		tampilPratinjau(w, r, db, string(isi))
	}
}

func tampilPratinjau(w http.ResponseWriter, r *http.Request, db *sql.DB, isi string) {
	baris, err := parseImpor(r.Context(), db, isi)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		render(w, r, tplAnggotaImpor, HalamanImpor{Pesan: err.Error()})
		return
	}

	h := HalamanImpor{Baris: baris, Berkas: isi}
	for _, b := range baris {
		if len(b.Galat) > 0 {
			h.AdaGalat = true
		}
	}
	if h.AdaGalat {
		w.WriteHeader(http.StatusBadRequest)
	}
	render(w, r, tplAnggotaImpor, h)
}

// anggotaImporSimpanHandler memvalidasi ulang isi CSV, lalu menyimpan semua baris dalam satu
// transaksi. Bila ada satu saja baris bermasalah, tidak ada yang disimpan.
func anggotaImporSimpanHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		isi := r.PostFormValue("berkas")
		baris, err := parseImpor(r.Context(), db, isi)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			render(w, r, tplAnggotaImpor, HalamanImpor{Pesan: err.Error()})
			return
		}
		for _, b := range baris {
			if len(b.Galat) > 0 {
				tampilPratinjau(w, r, db, isi)
				return
			}
		}

		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			handleError(w, err)
			return
		}
		defer tx.Rollback()

		pelaku := penggunaDariRequest(r)
		for _, b := range baris {
			if _, err := tambahAnggota(r.Context(), tx, pelaku, b.Anggota, b.Pokok, b.Wajib, b.Sukarela); err != nil {
				handleError(w, err)
				return
			}
		}
		if err := tx.Commit(); err != nil {
			handleError(w, err)
			return
		}
		http.Redirect(w, r, "/anggota", http.StatusSeeOther)
	}
}

// parseAngka membaca angka dari spreadsheet, toleran terhadap "Rp" dan titik ribuan.
func parseAngka(s string) (int64, error) {
	s = strings.NewReplacer("Rp", "", "rp", "", ".", "", " ", "").Replace(s)
	if s == "" {
		return 0, nil
	}
	return strconv.ParseInt(s, 10, 64)
}

// parseImpor membaca CSV (pemisah koma atau titik koma, sesuai ekspor Excel) dan memvalidasi tiap baris.
// Kolom wajib: nama, nik, departemen, tanggal_daftar. Opsional: kontak, simpanan_pokok, saldo_wajib, saldo_sukarela.
func parseImpor(ctx context.Context, db *sql.DB, isi string) ([]BarisImpor, error) {
	isi = strings.TrimPrefix(isi, "\ufeff")
	judul, _, _ := strings.Cut(isi, "\n")

	cr := csv.NewReader(strings.NewReader(isi))
	cr.Comma = ','
	if strings.Count(judul, ";") > strings.Count(judul, ",") {
		cr.Comma = ';'
	}
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true

	rekaman, err := cr.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("berkas CSV tidak bisa dibaca: %w", err)
	}
	if len(rekaman) < 2 {
		return nil, errors.New("berkas kosong: minimal ada baris judul dan satu baris data")
	}

	kolom := map[string]int{}
	for i, nama := range rekaman[0] {
		kolom[strings.ToLower(strings.TrimSpace(nama))] = i
	}
	for _, wajib := range []string{"nama", "nik", "departemen", "tanggal_daftar"} {
		if _, ada := kolom[wajib]; !ada {
			return nil, fmt.Errorf("kolom %q tidak ditemukan pada baris judul", wajib)
		}
	}
	ambil := func(baris []string, nama string) string {
		i, ada := kolom[nama]
		if !ada || i >= len(baris) {
			return ""
		}
		return strings.TrimSpace(baris[i])
	}

	var hasil []BarisImpor
	sudahAda := map[string]bool{}
	for i, r := range rekaman[1:] {
		if strings.TrimSpace(strings.Join(r, "")) == "" {
			continue // baris kosong sisa spreadsheet
		}

		b := BarisImpor{No: i + 2}
		a := Anggota{
			Nama:       ambil(r, "nama"),
			NIK:        ambil(r, "nik"),
			Departemen: ambil(r, "departemen"),
			Kontak:     ambil(r, "kontak"),
		}
		if pesan := validasiAnggota(a); pesan != "" {
			b.Galat = append(b.Galat, pesan)
		}

		tgl, err := parseTanggal(ambil(r, "tanggal_daftar"))
		if err != nil {
			b.Galat = append(b.Galat, "tanggal_daftar tidak valid (pakai YYYY-MM-DD atau DD/MM/YYYY)")
		}
		a.TanggalDaftar = tgl

		if a.NIK != "" {
			if sudahAda[a.NIK] {
				b.Galat = append(b.Galat, "NIK ganda di dalam berkas")
			}
			sudahAda[a.NIK] = true

			var n int
			if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM anggota WHERE nik = ?", a.NIK).Scan(&n); err != nil {
				return nil, err
			}
			if n > 0 {
				b.Galat = append(b.Galat, "NIK sudah terdaftar")
			}
		}

		pokok, err := parseAngka(ambil(r, "simpanan_pokok"))
		if err != nil || (pokok != 0 && pokok != simpananPokok) {
			b.Galat = append(b.Galat, fmt.Sprintf("simpanan_pokok harus 0 atau %d", simpananPokok))
		}
		b.Pokok = pokok == simpananPokok

		wajib, err := parseAngka(ambil(r, "saldo_wajib"))
		if err != nil || wajib < 0 {
			b.Galat = append(b.Galat, "saldo_wajib harus berupa angka 0 atau lebih")
			wajib = 0
		}
		b.Wajib = wajib

		sukarela, err := parseAngka(ambil(r, "saldo_sukarela"))
		if err != nil || sukarela < 0 {
			b.Galat = append(b.Galat, "saldo_sukarela harus berupa angka 0 atau lebih")
			sukarela = 0
		}
		b.Sukarela = sukarela

		b.Anggota = a
		hasil = append(hasil, b)
	}
	if len(hasil) == 0 {
		return nil, errors.New("tidak ada baris data pada berkas")
	}
	return hasil, nil
}
