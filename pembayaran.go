package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ===== Modul F & G: pembayaran angsuran dan pelunasan dipercepat =====

type PembayaranDaftarItem struct {
	PembayaranRingkas
	PinjamanID   int
	NoPinjaman   string
	AnggotaID    int
	NomorAnggota string
	NamaAnggota  string
}

type FilterPembayaran struct {
	Q       string
	Jenis   string
	Status  string
	Dari    string
	Sampai  string
	Halaman int
}

type HalamanPembayaran struct {
	Daftar        []PembayaranDaftarItem
	Filter        FilterPembayaran
	Total         int
	Halaman       int
	JumlahHalaman int
	LinkPrev      template.URL
	LinkNext      template.URL
}

type PinjamanAktifPilihan struct {
	ID           int
	NoPinjaman   string
	NomorAnggota string
	NamaAnggota  string
}

type RingkasanAlokasiPerAngsuran struct {
	AngsuranKe int
	Denda      int64
	Jasa       int64
	Pokok      int64
	Jumlah     int64
}

type FormPembayaran struct {
	Pesan          string
	PinjamanList   []PinjamanAktifPilihan
	Pinjaman       *Pinjaman
	Ringkasan      *RingkasanPinjaman
	TagihanJT      int64
	Pratinjau      *HasilAlokasi
	PratinjauBaris []RingkasanAlokasiPerAngsuran
	PinjamanID     int
	TanggalBayar   time.Time
	Jumlah         int64
	Metode         string
	Keterangan     string
	IdempotencyKey string
}

type AlokasiDetail struct {
	AngsuranKe    sql.NullInt64
	Komponen      string
	Jumlah        int64
	HariTerlambat int
}

type HalamanKuitansiPembayaran struct {
	Pembayaran  PembayaranRingkas
	Pinjaman    Pinjaman
	Ringkasan   RingkasanPinjaman
	Alokasi     []AlokasiDetail
	JasaBebas   int64
}

type HalamanPelunasan struct {
	Pinjaman       Pinjaman
	Ringkasan      RingkasanPinjaman
	Kuotasi        *KuotasiPelunasan
	Tanggal        time.Time
	Metode         string
	Keterangan     string
	IdempotencyKey string
	Pesan          string
	PesanInfo      string
}

// ===== Daftar riwayat pembayaran (FR-F10) =====

func pembayaranHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		f := FilterPembayaran{
			Q:       strings.TrimSpace(q.Get("q")),
			Jenis:   q.Get("jenis"),
			Status:  q.Get("status"),
			Dari:    q.Get("dari"),
			Sampai:  q.Get("sampai"),
			Halaman: nomorHalaman(r),
		}
		h, err := ambilDaftarPembayaran(r.Context(), db, f)
		if err != nil {
			handleError(w, err)
			return
		}
		render(w, r, tplPembayaran, h)
	}
}

func ambilDaftarPembayaran(ctx context.Context, db *sql.DB, f FilterPembayaran) (HalamanPembayaran, error) {
	h := HalamanPembayaran{Filter: f}

	where := "WHERE 1 = 1"
	var args []any
	if f.Q != "" {
		where += " AND (a.nama LIKE ? OR a.nomor_anggota LIKE ? OR p.no_pinjaman LIKE ? OR b.no_bukti LIKE ?)"
		cari := "%" + f.Q + "%"
		args = append(args, cari, cari, cari, cari)
	}
	if f.Jenis == "ANGSURAN" || f.Jenis == "PELUNASAN_DIPERCEPAT" {
		where += " AND b.jenis = ?"
		args = append(args, f.Jenis)
	}
	if f.Status == "VALID" || f.Status == "BATAL" {
		where += " AND b.status = ?"
		args = append(args, f.Status)
	}
	if f.Dari != "" {
		if t, err := parseTanggal(f.Dari); err == nil {
			where += " AND b.tanggal_bayar >= ?"
			args = append(args, iso(t))
		}
	}
	if f.Sampai != "" {
		if t, err := parseTanggal(f.Sampai); err == nil {
			where += " AND b.tanggal_bayar <= ?"
			args = append(args, iso(t))
		}
	}

	if err := db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM pembayaran b JOIN pinjaman p ON p.id = b.pinjaman_id JOIN anggota a ON a.id = p.anggota_id "+where, args...,
	).Scan(&h.Total); err != nil {
		return h, err
	}
	h.JumlahHalaman, h.Halaman = hitungHalaman(h.Total, f.Halaman)

	query := `SELECT b.id, COALESCE(b.no_bukti, ''), b.jenis, b.tanggal_bayar, b.jumlah_bayar, b.metode, b.keterangan, b.status, COALESCE(b.alasan_batal, ''),
		b.pinjaman_id, COALESCE(p.no_pinjaman, ''), a.id, COALESCE(a.nomor_anggota, ''), a.nama,
		COALESCE((SELECT SUM(x.jumlah) FROM pembayaran_alokasi x WHERE x.pembayaran_id = b.id AND x.komponen = 'DENDA'), 0),
		COALESCE((SELECT SUM(x.jumlah) FROM pembayaran_alokasi x WHERE x.pembayaran_id = b.id AND x.komponen = 'JASA'), 0),
		COALESCE((SELECT SUM(x.jumlah) FROM pembayaran_alokasi x WHERE x.pembayaran_id = b.id AND x.komponen = 'POKOK'), 0),
		COALESCE((SELECT SUM(x.jumlah) FROM pembayaran_alokasi x WHERE x.pembayaran_id = b.id AND x.komponen = 'BIAYA_ADMIN'), 0)
		FROM pembayaran b
		JOIN pinjaman p ON p.id = b.pinjaman_id
		JOIN anggota a ON a.id = p.anggota_id ` + where + `
		ORDER BY b.tanggal_bayar DESC, b.id DESC LIMIT ? OFFSET ?`

	argsDaftar := append([]any{}, args...)
	argsDaftar = append(argsDaftar, perHalaman, (h.Halaman-1)*perHalaman)

	rows, err := db.QueryContext(ctx, query, argsDaftar...)
	if err != nil {
		return h, err
	}
	defer rows.Close()

	for rows.Next() {
		var item PembayaranDaftarItem
		if err := rows.Scan(&item.ID, &item.NoBukti, &item.Jenis, &item.Tanggal, &item.Jumlah, &item.Metode, &item.Keterangan, &item.Status, &item.AlasanBatal,
			&item.PinjamanID, &item.NoPinjaman, &item.AnggotaID, &item.NomorAnggota, &item.NamaAnggota,
			&item.TotalDenda, &item.TotalJasa, &item.TotalPokok, &item.TotalAdmin); err != nil {
			return h, err
		}
		h.Daftar = append(h.Daftar, item)
	}
	if err := rows.Err(); err != nil {
		return h, err
	}

	filter := url.Values{}
	if f.Q != "" {
		filter.Set("q", f.Q)
	}
	if f.Jenis != "" {
		filter.Set("jenis", f.Jenis)
	}
	if f.Status != "" {
		filter.Set("status", f.Status)
	}
	if f.Dari != "" {
		filter.Set("dari", f.Dari)
	}
	if f.Sampai != "" {
		filter.Set("sampai", f.Sampai)
	}
	if h.Halaman > 1 {
		h.LinkPrev = linkHalaman("/pembayaran", filter, h.Halaman-1)
	}
	if h.Halaman < h.JumlahHalaman {
		h.LinkNext = linkHalaman("/pembayaran", filter, h.Halaman+1)
	}
	return h, nil
}

// ===== Form pembayaran angsuran & pratinjau alokasi (FR-F01 s.d. FR-F07) =====

func ambilPinjamanAktifPilihan(ctx context.Context, db *sql.DB) ([]PinjamanAktifPilihan, error) {
	rows, err := db.QueryContext(ctx, `SELECT p.id, COALESCE(p.no_pinjaman, ''), COALESCE(a.nomor_anggota, ''), a.nama
		FROM pinjaman p JOIN anggota a ON a.id = p.anggota_id
		WHERE p.status = 'AKTIF' ORDER BY p.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []PinjamanAktifPilihan
	for rows.Next() {
		var x PinjamanAktifPilihan
		if err := rows.Scan(&x.ID, &x.NoPinjaman, &x.NomorAnggota, &x.NamaAnggota); err != nil {
			return nil, err
		}
		list = append(list, x)
	}
	return list, rows.Err()
}

func kelompokkanAlokasi(alokasi []ItemAlokasi) []RingkasanAlokasiPerAngsuran {
	var hasil []RingkasanAlokasiPerAngsuran
	indeks := map[int]int{}
	for _, a := range alokasi {
		pos, ada := indeks[a.AngsuranKe]
		if !ada {
			pos = len(hasil)
			indeks[a.AngsuranKe] = pos
			hasil = append(hasil, RingkasanAlokasiPerAngsuran{AngsuranKe: a.AngsuranKe})
		}
		switch a.Komponen {
		case "DENDA":
			hasil[pos].Denda += a.Jumlah
		case "JASA":
			hasil[pos].Jasa += a.Jumlah
		case "POKOK":
			hasil[pos].Pokok += a.Jumlah
		}
		hasil[pos].Jumlah += a.Jumlah
	}
	return hasil
}

func bangunFormPembayaran(ctx context.Context, db *sql.DB, pinjamanID int, tglBayar time.Time, jumlah int64, metode, keterangan, idemKey string) (FormPembayaran, error) {
	list, err := ambilPinjamanAktifPilihan(ctx, db)
	if err != nil {
		return FormPembayaran{}, err
	}
	if metode == "" {
		metode = "Tunai"
	}
	if tglBayar.IsZero() {
		tglBayar = tanggalHariIniWIB()
	}
	if idemKey == "" {
		idemKey, _ = buatToken()
	}

	f := FormPembayaran{
		PinjamanList:   list,
		PinjamanID:     pinjamanID,
		TanggalBayar:   tglBayar,
		Jumlah:         jumlah,
		Metode:         metode,
		Keterangan:     keterangan,
		IdempotencyKey: idemKey,
	}
	if pinjamanID <= 0 {
		return f, nil
	}

	p, err := getPinjamanById(ctx, db, pinjamanID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			f.Pesan = "Pinjaman tidak ditemukan"
			return f, nil
		}
		return f, err
	}
	f.Pinjaman = &p

	jadwal, err := ambilJadwalPinjaman(ctx, db, pinjamanID)
	if err != nil {
		return f, err
	}
	r := hitungRingkasanPinjaman(jadwal, tglBayar, p.DendaPerHari)
	f.Ringkasan = &r

	// Tagihan jatuh tempo (atau jatuh tempo <= tglBayar)
	tgl := normalTanggal(tglBayar)
	for _, d := range r.Detail {
		if !d.Baris.SudahLunas() && !normalTanggal(d.Baris.TanggalJatuhTempo).After(tgl) {
			f.TagihanJT += d.SisaTotal
		}
	}

	if p.Status != "AKTIF" {
		f.Pesan = "Pinjaman tidak berstatus AKTIF"
		return f, nil
	}
	if normalTanggal(tglBayar).After(tanggalHariIniWIB()) {
		f.Pesan = "Tanggal bayar tidak boleh melebihi hari ini (FR-F02)"
		return f, nil
	}
	if !p.TanggalPencairan.IsZero() && normalTanggal(tglBayar).Before(normalTanggal(p.TanggalPencairan)) {
		f.Pesan = "Tanggal bayar tidak boleh sebelum tanggal pencairan (FR-F02)"
		return f, nil
	}

	if f.Jumlah == 0 {
		if f.TagihanJT > 0 {
			f.Jumlah = f.TagihanJT
		} else {
			for _, d := range r.Detail {
				if !d.Baris.SudahLunas() {
					f.Jumlah = d.SisaTotal
					break
				}
			}
		}
	}

	if f.Jumlah > 0 {
		hasil, err := hitungAlokasiPembayaran(jadwal, tglBayar, p.DendaPerHari, f.Jumlah)
		if err != nil {
			f.Pesan = err.Error()
		} else {
			f.Pratinjau = &hasil
			f.PratinjauBaris = kelompokkanAlokasi(hasil.Alokasi)
		}
	}
	return f, nil
}

func pembayaranFormHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		pinjamanID, _ := strconv.Atoi(q.Get("pinjaman_id"))
		tgl := tanggalHariIniWIB()
		if s := q.Get("tanggal_bayar"); s != "" {
			if t, err := parseTanggal(s); err == nil {
				tgl = t
			}
		}
		jumlah, _ := parseAngka(q.Get("jumlah"))
		metode := q.Get("metode")

		f, err := bangunFormPembayaran(r.Context(), db, pinjamanID, tgl, jumlah, metode, "", "")
		if err != nil {
			handleError(w, err)
			return
		}
		render(w, r, tplPembayaranForm, f)
	}
}

func pembayaranSimpanHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		pinjamanID, _ := strconv.Atoi(r.PostFormValue("pinjaman_id"))
		tgl, errTgl := parseTanggal(r.PostFormValue("tanggal_bayar"))
		jumlah, errJml := parseAngka(r.PostFormValue("jumlah"))
		metode := strings.TrimSpace(r.PostFormValue("metode"))
		keterangan := strings.TrimSpace(r.PostFormValue("keterangan"))
		idemKey := strings.TrimSpace(r.PostFormValue("idempotency_key"))

		tampilError := func(kode int, pesan string) {
			f, err := bangunFormPembayaran(ctx, db, pinjamanID, tgl, jumlah, metode, keterangan, idemKey)
			if err != nil {
				handleError(w, err)
				return
			}
			f.Pesan = pesan
			w.WriteHeader(kode)
			render(w, r, tplPembayaranForm, f)
		}

		if pinjamanID <= 0 {
			tampilError(http.StatusBadRequest, "Pilih pinjaman aktif terlebih dahulu")
			return
		}
		if errTgl != nil || tgl.IsZero() {
			tampilError(http.StatusBadRequest, "Tanggal bayar wajib diisi dengan benar")
			return
		}
		if normalTanggal(tgl).After(tanggalHariIniWIB()) {
			tampilError(http.StatusBadRequest, "Tanggal bayar tidak boleh melebihi tanggal hari ini (FR-F02)")
			return
		}
		if errJml != nil || jumlah <= 0 {
			tampilError(http.StatusBadRequest, "Jumlah pembayaran harus lebih dari nol")
			return
		}
		if metode == "" {
			tampilError(http.StatusBadRequest, "Metode pembayaran wajib dipilih")
			return
		}

		bayarID, pesanBisnis, err := simpanPembayaranAngsuran(ctx, db, penggunaDariRequest(r), pinjamanID, tgl, jumlah, metode, keterangan, idemKey)
		if pesanBisnis != "" {
			tampilError(http.StatusConflict, pesanBisnis)
			return
		}
		if err != nil {
			handleError(w, err)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/pembayaran/%d/kuitansi", bayarID), http.StatusSeeOther)
	}
}

func simpanPembayaranAngsuran(ctx context.Context, db *sql.DB, pelaku *Pengguna, pinjamanID int, tglBayar time.Time, jumlah int64, metode, keterangan, idemKey string) (int, string, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, "", err
	}
	defer tx.Rollback()

	// FR-F07: idempotency key mencegah double submit tombol simpan
	if idemKey != "" {
		var existingID int
		err := tx.QueryRowContext(ctx, "SELECT id FROM pembayaran WHERE idempotency_key = ?", idemKey).Scan(&existingID)
		if err == nil {
			_ = tx.Rollback()
			return existingID, "", nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return 0, "", err
		}
	}

	var statusPinjaman string
	var tglCair sql.NullTime
	var dendaPerHari int64
	err = tx.QueryRowContext(ctx,
		"SELECT status, tanggal_pencairan, denda_per_hari FROM pinjaman WHERE id = ? FOR UPDATE", pinjamanID,
	).Scan(&statusPinjaman, &tglCair, &dendaPerHari)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, "Pinjaman tidak ditemukan", nil
		}
		return 0, "", err
	}
	if statusPinjaman != "AKTIF" {
		return 0, "Pembayaran hanya dapat dicatat untuk pinjaman berstatus AKTIF", nil
	}
	if tglCair.Valid && normalTanggal(tglBayar).Before(normalTanggal(tglCair.Time)) {
		return 0, "Tanggal bayar tidak boleh sebelum tanggal pencairan pinjaman (FR-F02)", nil
	}

	rows, err := tx.QueryContext(ctx, `SELECT id, pinjaman_id, angsuran_ke, tanggal_jatuh_tempo,
		pokok, jasa, pokok_terbayar, jasa_terbayar, denda_terbayar, jasa_dibebaskan, tanggal_lunas, status
		FROM jadwal_angsuran WHERE pinjaman_id = ? ORDER BY angsuran_ke ASC FOR UPDATE`, pinjamanID)
	if err != nil {
		return 0, "", err
	}
	var jadwal []BarisJadwal
	for rows.Next() {
		var b BarisJadwal
		var tglLunas sql.NullTime
		if err := rows.Scan(&b.ID, &b.PinjamanID, &b.AngsuranKe, &b.TanggalJatuhTempo,
			&b.Pokok, &b.Jasa, &b.PokokTerbayar, &b.JasaTerbayar, &b.DendaTerbayar, &b.JasaDibebaskan, &tglLunas, &b.Status); err != nil {
			rows.Close()
			return 0, "", err
		}
		if tglLunas.Valid {
			b.TanggalLunas = tglLunas.Time
		}
		jadwal = append(jadwal, b)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, "", err
	}
	rows.Close()

	hasil, err := hitungAlokasiPembayaran(jadwal, tglBayar, dendaPerHari, jumlah)
	if err != nil {
		return 0, err.Error(), nil
	}

	var idemSQL any = nil
	if idemKey != "" {
		idemSQL = idemKey
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO pembayaran
		(idempotency_key, pinjaman_id, jenis, tanggal_bayar, jumlah_bayar, metode, keterangan, status, created_at)
		VALUES (?, ?, 'ANGSURAN', ?, ?, ?, ?, 'VALID', ?)`,
		idemSQL, pinjamanID, iso(tglBayar), jumlah, metode, keterangan, time.Now(),
	)
	if err != nil {
		if isDuplikat(err) && idemKey != "" {
			var existingID int
			if err2 := db.QueryRowContext(ctx, "SELECT id FROM pembayaran WHERE idempotency_key = ?", idemKey).Scan(&existingID); err2 == nil {
				return existingID, "", nil
			}
		}
		return 0, "", err
	}
	bayarID, err := res.LastInsertId()
	if err != nil {
		return 0, "", err
	}
	noBukti := fmt.Sprintf("BYR-%s-%04d", tglBayar.Format("200601"), bayarID)
	if _, err := tx.ExecContext(ctx, "UPDATE pembayaran SET no_bukti = ? WHERE id = ?", noBukti, bayarID); err != nil {
		return 0, "", err
	}

	for _, item := range hasil.Alokasi {
		var jid any = nil
		if item.JadwalID > 0 {
			jid = item.JadwalID
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO pembayaran_alokasi
			(pembayaran_id, jadwal_angsuran_id, komponen, jumlah, hari_terlambat)
			VALUES (?, ?, ?, ?, ?)`,
			bayarID, jid, item.Komponen, item.Jumlah, item.HariTerlambat,
		); err != nil {
			return 0, "", err
		}
	}

	for i, baru := range hasil.JadwalBaru {
		lama := jadwal[i]
		if baru.PokokTerbayar == lama.PokokTerbayar &&
			baru.JasaTerbayar == lama.JasaTerbayar &&
			baru.DendaTerbayar == lama.DendaTerbayar &&
			baru.Status == lama.Status {
			continue
		}
		var tglLunasSQL any = nil
		if !baru.TanggalLunas.IsZero() {
			tglLunasSQL = iso(baru.TanggalLunas)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE jadwal_angsuran
			SET pokok_terbayar = ?, jasa_terbayar = ?, denda_terbayar = ?, tanggal_lunas = ?, status = ?
			WHERE id = ?`,
			baru.PokokTerbayar, baru.JasaTerbayar, baru.DendaTerbayar, tglLunasSQL, baru.Status, baru.ID,
		); err != nil {
			return 0, "", err
		}
	}

	if hasil.PinjamanLunas {
		if _, err := tx.ExecContext(ctx,
			"UPDATE pinjaman SET status = 'LUNAS', tanggal_lunas = ?, jenis_pelunasan = 'NORMAL' WHERE id = ?",
			iso(tglBayar), pinjamanID,
		); err != nil {
			return 0, "", err
		}
	}

	if err := catatAudit(ctx, tx, pelaku, "TAMBAH", "pembayaran", int(bayarID), nil, map[string]any{
		"no_bukti":    noBukti,
		"pinjaman_id": pinjamanID,
		"tanggal":     iso(tglBayar),
		"jumlah":      jumlah,
		"denda":       hasil.TotalDenda,
		"jasa":        hasil.TotalJasa,
		"pokok":       hasil.TotalPokok,
		"lunas":       hasil.PinjamanLunas,
	}, keterangan); err != nil {
		return 0, "", err
	}

	if err := tx.Commit(); err != nil {
		return 0, "", err
	}
	return int(bayarID), "", nil
}

// ===== Kuitansi pembayaran (FR-F08) =====

func pembayaranKuitansiHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		ctx := r.Context()

		var pb PembayaranRingkas
		var pinjamanID int
		err = db.QueryRowContext(ctx, `SELECT b.id, COALESCE(b.no_bukti, ''), b.pinjaman_id, b.jenis, b.tanggal_bayar,
			b.jumlah_bayar, b.metode, b.keterangan, b.status, COALESCE(b.alasan_batal, ''),
			COALESCE((SELECT SUM(x.jumlah) FROM pembayaran_alokasi x WHERE x.pembayaran_id = b.id AND x.komponen = 'DENDA'), 0),
			COALESCE((SELECT SUM(x.jumlah) FROM pembayaran_alokasi x WHERE x.pembayaran_id = b.id AND x.komponen = 'JASA'), 0),
			COALESCE((SELECT SUM(x.jumlah) FROM pembayaran_alokasi x WHERE x.pembayaran_id = b.id AND x.komponen = 'POKOK'), 0),
			COALESCE((SELECT SUM(x.jumlah) FROM pembayaran_alokasi x WHERE x.pembayaran_id = b.id AND x.komponen = 'BIAYA_ADMIN'), 0)
			FROM pembayaran b WHERE b.id = ?`, id).Scan(
			&pb.ID, &pb.NoBukti, &pinjamanID, &pb.Jenis, &pb.Tanggal, &pb.Jumlah, &pb.Metode, &pb.Keterangan, &pb.Status, &pb.AlasanBatal,
			&pb.TotalDenda, &pb.TotalJasa, &pb.TotalPokok, &pb.TotalAdmin,
		)
		if err != nil {
			handleError(w, err)
			return
		}

		p, err := getPinjamanById(ctx, db, pinjamanID)
		if err != nil {
			handleError(w, err)
			return
		}
		jadwal, err := ambilJadwalPinjaman(ctx, db, pinjamanID)
		if err != nil {
			handleError(w, err)
			return
		}
		ringkasan := hitungRingkasanPinjaman(jadwal, tanggalHariIniWIB(), p.DendaPerHari)

		rows, err := db.QueryContext(ctx, `SELECT g.angsuran_ke, a.komponen, a.jumlah, a.hari_terlambat
			FROM pembayaran_alokasi a
			LEFT JOIN jadwal_angsuran g ON g.id = a.jadwal_angsuran_id
			WHERE a.pembayaran_id = ?
			ORDER BY COALESCE(g.angsuran_ke, 9999), FIELD(a.komponen, 'DENDA', 'JASA', 'POKOK', 'BIAYA_ADMIN')`, id)
		if err != nil {
			handleError(w, err)
			return
		}
		defer rows.Close()
		var alokasi []AlokasiDetail
		for rows.Next() {
			var ad AlokasiDetail
			if err := rows.Scan(&ad.AngsuranKe, &ad.Komponen, &ad.Jumlah, &ad.HariTerlambat); err != nil {
				handleError(w, err)
				return
			}
			alokasi = append(alokasi, ad)
		}
		if err := rows.Err(); err != nil {
			handleError(w, err)
			return
		}

		var jasaBebas int64
		if pb.Jenis == "PELUNASAN_DIPERCEPAT" && pb.Status == "VALID" {
			_ = db.QueryRowContext(ctx, "SELECT COALESCE(SUM(jasa_dibebaskan), 0) FROM jadwal_angsuran WHERE pinjaman_id = ?", pinjamanID).Scan(&jasaBebas)
		}

		render(w, r, tplPembayaranKuitansi, HalamanKuitansiPembayaran{
			Pembayaran: pb,
			Pinjaman:   p,
			Ringkasan:  ringkasan,
			Alokasi:    alokasi,
			JasaBebas:  jasaBebas,
		})
	}
}

// ===== Pembatalan pembayaran terbaru (BR-27, FR-F09) =====

func pembayaranBatalHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		alasan := strings.TrimSpace(r.PostFormValue("alasan"))
		if alasan == "" {
			http.Error(w, "Alasan pembatalan pembayaran wajib diisi", http.StatusBadRequest)
			return
		}

		pinjamanID, pesanBisnis, err := batalkanPembayaran(r.Context(), db, penggunaDariRequest(r), id, alasan)
		if pesanBisnis != "" {
			if pinjamanID > 0 {
				tampilDetailPinjaman(w, r, db, pinjamanID, pesanBisnis, http.StatusConflict)
				return
			}
			http.Error(w, pesanBisnis, http.StatusConflict)
			return
		}
		if err != nil {
			handleError(w, err)
			return
		}

		kembali := r.PostFormValue("kembali")
		if strings.HasPrefix(kembali, "/") && !strings.HasPrefix(kembali, "//") {
			http.Redirect(w, r, kembali, http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/pinjaman/%d", pinjamanID), http.StatusSeeOther)
	}
}

func batalkanPembayaran(ctx context.Context, db *sql.DB, pelaku *Pengguna, id int, alasan string) (int, string, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, "", err
	}
	defer tx.Rollback()

	var pinjamanID int
	var noBukti, jenis, status string
	var jumlahBayar int64
	err = tx.QueryRowContext(ctx,
		"SELECT COALESCE(no_bukti, ''), pinjaman_id, jenis, jumlah_bayar, status FROM pembayaran WHERE id = ? FOR UPDATE", id,
	).Scan(&noBukti, &pinjamanID, &jenis, &jumlahBayar, &status)
	if err != nil {
		return 0, "", err
	}
	if status == "BATAL" {
		return pinjamanID, "Pembayaran ini sudah dibatalkan", nil
	}

	var statusPinjaman string
	if err := tx.QueryRowContext(ctx, "SELECT status FROM pinjaman WHERE id = ? FOR UPDATE", pinjamanID).Scan(&statusPinjaman); err != nil {
		return pinjamanID, "", err
	}

	// BR-27: hanya pembayaran VALID terbaru pada pinjaman tersebut yang boleh dibatalkan
	var terbaruID int
	if err := tx.QueryRowContext(ctx,
		"SELECT id FROM pembayaran WHERE pinjaman_id = ? AND status = 'VALID' ORDER BY id DESC LIMIT 1", pinjamanID,
	).Scan(&terbaruID); err != nil {
		return pinjamanID, "", err
	}
	if terbaruID != id {
		return pinjamanID, "Hanya pembayaran VALID terbaru pada pinjaman ini yang dapat dibatalkan (BR-27)", nil
	}

	// Kunci seluruh jadwal angsuran pinjaman ini
	rowsJadwal, err := tx.QueryContext(ctx, `SELECT id, pinjaman_id, angsuran_ke, tanggal_jatuh_tempo,
		pokok, jasa, pokok_terbayar, jasa_terbayar, denda_terbayar, jasa_dibebaskan, tanggal_lunas, status
		FROM jadwal_angsuran WHERE pinjaman_id = ? ORDER BY angsuran_ke ASC FOR UPDATE`, pinjamanID)
	if err != nil {
		return pinjamanID, "", err
	}
	jadwalMap := map[int]*BarisJadwal{}
	var jadwalList []*BarisJadwal
	for rowsJadwal.Next() {
		var b BarisJadwal
		var tglLunas sql.NullTime
		if err := rowsJadwal.Scan(&b.ID, &b.PinjamanID, &b.AngsuranKe, &b.TanggalJatuhTempo,
			&b.Pokok, &b.Jasa, &b.PokokTerbayar, &b.JasaTerbayar, &b.DendaTerbayar, &b.JasaDibebaskan, &tglLunas, &b.Status); err != nil {
			rowsJadwal.Close()
			return pinjamanID, "", err
		}
		if tglLunas.Valid {
			b.TanggalLunas = tglLunas.Time
		}
		jadwalMap[b.ID] = &b
		jadwalList = append(jadwalList, &b)
	}
	if err := rowsJadwal.Err(); err != nil {
		rowsJadwal.Close()
		return pinjamanID, "", err
	}
	rowsJadwal.Close()

	rowsAlok, err := tx.QueryContext(ctx,
		"SELECT jadwal_angsuran_id, komponen, jumlah FROM pembayaran_alokasi WHERE pembayaran_id = ?", id)
	if err != nil {
		return pinjamanID, "", err
	}
	terkena := map[int]bool{}
	for rowsAlok.Next() {
		var jid sql.NullInt64
		var komponen string
		var jumlah int64
		if err := rowsAlok.Scan(&jid, &komponen, &jumlah); err != nil {
			rowsAlok.Close()
			return pinjamanID, "", err
		}
		if !jid.Valid {
			continue
		}
		b, ada := jadwalMap[int(jid.Int64)]
		if !ada {
			continue
		}
		terkena[b.ID] = true
		switch komponen {
		case "DENDA":
			b.DendaTerbayar = maxInt64(0, b.DendaTerbayar-jumlah)
		case "JASA":
			b.JasaTerbayar = maxInt64(0, b.JasaTerbayar-jumlah)
		case "POKOK":
			b.PokokTerbayar = maxInt64(0, b.PokokTerbayar-jumlah)
		}
	}
	if err := rowsAlok.Err(); err != nil {
		rowsAlok.Close()
		return pinjamanID, "", err
	}
	rowsAlok.Close()

	for _, b := range jadwalList {
		if jenis == "PELUNASAN_DIPERCEPAT" && b.Status == "LUNAS_DIPERCEPAT" {
			b.JasaDibebaskan = 0
			terkena[b.ID] = true
		}
		if !terkena[b.ID] {
			continue
		}
		var tglLunasSQL any = nil
		if b.SisaPokok() == 0 && b.SisaJasa() == 0 {
			b.Status = "LUNAS"
			if !b.TanggalLunas.IsZero() {
				tglLunasSQL = iso(b.TanggalLunas)
			}
		} else if b.PokokTerbayar > 0 || b.JasaTerbayar > 0 || b.DendaTerbayar > 0 {
			b.Status = "SEBAGIAN"
		} else {
			b.Status = "BELUM_BAYAR"
		}
		if _, err := tx.ExecContext(ctx, `UPDATE jadwal_angsuran
			SET pokok_terbayar = ?, jasa_terbayar = ?, denda_terbayar = ?, jasa_dibebaskan = ?, tanggal_lunas = ?, status = ?
			WHERE id = ?`,
			b.PokokTerbayar, b.JasaTerbayar, b.DendaTerbayar, b.JasaDibebaskan, tglLunasSQL, b.Status, b.ID,
		); err != nil {
			return pinjamanID, "", err
		}
	}

	if _, err := tx.ExecContext(ctx,
		"UPDATE pembayaran SET status = 'BATAL', alasan_batal = ? WHERE id = ?", alasan, id,
	); err != nil {
		return pinjamanID, "", err
	}

	if statusPinjaman == "LUNAS" {
		if _, err := tx.ExecContext(ctx,
			"UPDATE pinjaman SET status = 'AKTIF', tanggal_lunas = NULL, jenis_pelunasan = NULL WHERE id = ?", pinjamanID,
		); err != nil {
			return pinjamanID, "", err
		}
	}

	if err := catatAudit(ctx, tx, pelaku, "BATAL", "pembayaran", id,
		map[string]any{"no_bukti": noBukti, "status": "VALID", "jumlah": jumlahBayar},
		map[string]any{"no_bukti": noBukti, "status": "BATAL", "alasan": alasan},
		alasan,
	); err != nil {
		return pinjamanID, "", err
	}
	return pinjamanID, "", tx.Commit()
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// ===== Modul G: Pelunasan Dipercepat (FR-G01 s.d. FR-G06, BR-28 s.d. BR-33) =====

func bangunHalamanPelunasan(ctx context.Context, db *sql.DB, pinjamanID int, tgl time.Time, metode, keterangan, idemKey string) (HalamanPelunasan, error) {
	p, err := getPinjamanById(ctx, db, pinjamanID)
	if err != nil {
		return HalamanPelunasan{}, err
	}
	jadwal, err := ambilJadwalPinjaman(ctx, db, pinjamanID)
	if err != nil {
		return HalamanPelunasan{}, err
	}
	if tgl.IsZero() {
		tgl = tanggalHariIniWIB()
	}
	if metode == "" {
		metode = "Transfer"
	}
	if idemKey == "" {
		idemKey, _ = buatToken()
	}

	r := hitungRingkasanPinjaman(jadwal, tgl, p.DendaPerHari)
	h := HalamanPelunasan{
		Pinjaman:       p,
		Ringkasan:      r,
		Tanggal:        tgl,
		Metode:         metode,
		Keterangan:     keterangan,
		IdempotencyKey: idemKey,
	}

	if p.Status != "AKTIF" {
		h.PesanInfo = "Pelunasan dipercepat hanya berlaku untuk pinjaman berstatus AKTIF (BR-28)."
		return h, nil
	}
	if normalTanggal(tgl).After(tanggalHariIniWIB()) {
		h.Pesan = "Tanggal pelunasan tidak boleh melebihi hari ini."
		return h, nil
	}
	if !p.TanggalPencairan.IsZero() && normalTanggal(tgl).Before(normalTanggal(p.TanggalPencairan)) {
		h.Pesan = "Tanggal pelunasan tidak boleh sebelum tanggal pencairan."
		return h, nil
	}

	q, err := hitungKuotasiPelunasan(jadwal, tgl, p.DendaPerHari, p.BiayaAdminPersen)
	if err != nil {
		h.PesanInfo = err.Error()
		return h, nil
	}
	h.Kuotasi = &q
	return h, nil
}

func pelunasanFormHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		tgl := tanggalHariIniWIB()
		if s := r.URL.Query().Get("tanggal"); s != "" {
			if t, err := parseTanggal(s); err == nil {
				tgl = t
			}
		}
		h, err := bangunHalamanPelunasan(r.Context(), db, id, tgl, r.URL.Query().Get("metode"), "", "")
		if err != nil {
			handleError(w, err)
			return
		}
		render(w, r, tplPinjamanPelunasan, h)
	}
}

func pelunasanProsesHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		ctx := r.Context()
		tgl, errTgl := parseTanggal(r.PostFormValue("tanggal_pelunasan"))
		jumlahBayar, errJml := parseAngka(r.PostFormValue("jumlah_bayar"))
		metode := strings.TrimSpace(r.PostFormValue("metode"))
		keterangan := strings.TrimSpace(r.PostFormValue("keterangan"))
		idemKey := strings.TrimSpace(r.PostFormValue("idempotency_key"))

		tampilError := func(kode int, pesan string) {
			h, err := bangunHalamanPelunasan(ctx, db, id, tgl, metode, keterangan, idemKey)
			if err != nil {
				handleError(w, err)
				return
			}
			h.Pesan = pesan
			w.WriteHeader(kode)
			render(w, r, tplPinjamanPelunasan, h)
		}

		if errTgl != nil || tgl.IsZero() {
			tampilError(http.StatusBadRequest, "Tanggal pelunasan wajib diisi dengan benar")
			return
		}
		if normalTanggal(tgl).After(tanggalHariIniWIB()) {
			tampilError(http.StatusBadRequest, "Tanggal pelunasan tidak boleh melebihi tanggal hari ini")
			return
		}
		if errJml != nil || jumlahBayar <= 0 {
			tampilError(http.StatusBadRequest, "Jumlah bayar harus lebih dari nol")
			return
		}
		if metode == "" {
			tampilError(http.StatusBadRequest, "Metode pembayaran wajib dipilih")
			return
		}

		bayarID, pesanBisnis, err := prosesPelunasanDipercepat(ctx, db, penggunaDariRequest(r), id, tgl, jumlahBayar, metode, keterangan, idemKey)
		if pesanBisnis != "" {
			tampilError(http.StatusConflict, pesanBisnis)
			return
		}
		if err != nil {
			handleError(w, err)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/pembayaran/%d/kuitansi", bayarID), http.StatusSeeOther)
	}
}

func prosesPelunasanDipercepat(ctx context.Context, db *sql.DB, pelaku *Pengguna, pinjamanID int, tgl time.Time, jumlahBayar int64, metode, keterangan, idemKey string) (int, string, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, "", err
	}
	defer tx.Rollback()

	if idemKey != "" {
		var existingID int
		err := tx.QueryRowContext(ctx, "SELECT id FROM pembayaran WHERE idempotency_key = ?", idemKey).Scan(&existingID)
		if err == nil {
			_ = tx.Rollback()
			return existingID, "", nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return 0, "", err
		}
	}

	var status string
	var tglCair sql.NullTime
	var dendaPerHari int64
	var biayaAdminPersen float64
	err = tx.QueryRowContext(ctx,
		"SELECT status, tanggal_pencairan, denda_per_hari, biaya_admin_persen FROM pinjaman WHERE id = ? FOR UPDATE", pinjamanID,
	).Scan(&status, &tglCair, &dendaPerHari, &biayaAdminPersen)
	if err != nil {
		return 0, "", err
	}
	if status != "AKTIF" {
		return 0, "Pelunasan dipercepat hanya untuk pinjaman berstatus AKTIF (BR-28)", nil
	}
	if tglCair.Valid && normalTanggal(tgl).Before(normalTanggal(tglCair.Time)) {
		return 0, "Tanggal pelunasan tidak boleh sebelum tanggal pencairan", nil
	}

	rows, err := tx.QueryContext(ctx, `SELECT id, pinjaman_id, angsuran_ke, tanggal_jatuh_tempo,
		pokok, jasa, pokok_terbayar, jasa_terbayar, denda_terbayar, jasa_dibebaskan, tanggal_lunas, status
		FROM jadwal_angsuran WHERE pinjaman_id = ? ORDER BY angsuran_ke ASC FOR UPDATE`, pinjamanID)
	if err != nil {
		return 0, "", err
	}
	var jadwal []BarisJadwal
	for rows.Next() {
		var b BarisJadwal
		var tglLunas sql.NullTime
		if err := rows.Scan(&b.ID, &b.PinjamanID, &b.AngsuranKe, &b.TanggalJatuhTempo,
			&b.Pokok, &b.Jasa, &b.PokokTerbayar, &b.JasaTerbayar, &b.DendaTerbayar, &b.JasaDibebaskan, &tglLunas, &b.Status); err != nil {
			rows.Close()
			return 0, "", err
		}
		if tglLunas.Valid {
			b.TanggalLunas = tglLunas.Time
		}
		jadwal = append(jadwal, b)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, "", err
	}
	rows.Close()

	// FR-G05: hitung ulang kuotasi saat diproses
	q, err := hitungKuotasiPelunasan(jadwal, tgl, dendaPerHari, biayaAdminPersen)
	if err != nil {
		return 0, err.Error(), nil
	}
	// FR-G03 & BR-33: harus tepat sama dengan total pelunasan
	if jumlahBayar != q.TotalPelunasan {
		return 0, fmt.Sprintf("Jumlah pelunasan dipercepat harus tepat %s (pelunasan sebagian ditolak) (BR-33)", rupiah(q.TotalPelunasan)), nil
	}

	var idemSQL any = nil
	if idemKey != "" {
		idemSQL = idemKey
	}
	if keterangan == "" {
		keterangan = "Pelunasan dipercepat"
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO pembayaran
		(idempotency_key, pinjaman_id, jenis, tanggal_bayar, jumlah_bayar, metode, keterangan, status, created_at)
		VALUES (?, ?, 'PELUNASAN_DIPERCEPAT', ?, ?, ?, ?, 'VALID', ?)`,
		idemSQL, pinjamanID, iso(tgl), q.TotalPelunasan, metode, keterangan, time.Now(),
	)
	if err != nil {
		if isDuplikat(err) && idemKey != "" {
			var existingID int
			if err2 := db.QueryRowContext(ctx, "SELECT id FROM pembayaran WHERE idempotency_key = ?", idemKey).Scan(&existingID); err2 == nil {
				return existingID, "", nil
			}
		}
		return 0, "", err
	}
	bayarID, err := res.LastInsertId()
	if err != nil {
		return 0, "", err
	}
	noBukti := fmt.Sprintf("LNS-%s-%04d", tgl.Format("200601"), bayarID)
	if _, err := tx.ExecContext(ctx, "UPDATE pembayaran SET no_bukti = ? WHERE id = ?", noBukti, bayarID); err != nil {
		return 0, "", err
	}

	for _, item := range q.Alokasi {
		var jid any = nil
		if item.JadwalID > 0 {
			jid = item.JadwalID
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO pembayaran_alokasi
			(pembayaran_id, jadwal_angsuran_id, komponen, jumlah, hari_terlambat)
			VALUES (?, ?, ?, ?, ?)`,
			bayarID, jid, item.Komponen, item.Jumlah, item.HariTerlambat,
		); err != nil {
			return 0, "", err
		}
	}

	for i, baru := range q.JadwalBaru {
		if jadwal[i].SudahLunas() {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE jadwal_angsuran
			SET pokok_terbayar = ?, jasa_terbayar = ?, denda_terbayar = ?, jasa_dibebaskan = ?, tanggal_lunas = ?, status = 'LUNAS_DIPERCEPAT'
			WHERE id = ?`,
			baru.PokokTerbayar, baru.JasaTerbayar, baru.DendaTerbayar, baru.JasaDibebaskan, iso(tgl), baru.ID,
		); err != nil {
			return 0, "", err
		}
	}

	if _, err := tx.ExecContext(ctx,
		"UPDATE pinjaman SET status = 'LUNAS', tanggal_lunas = ?, jenis_pelunasan = 'DIPERCEPAT' WHERE id = ?",
		iso(tgl), pinjamanID,
	); err != nil {
		return 0, "", err
	}

	if err := catatAudit(ctx, tx, pelaku, "PELUNASAN", "pembayaran", int(bayarID), nil, map[string]any{
		"no_bukti":            noBukti,
		"pinjaman_id":         pinjamanID,
		"tanggal_pelunasan":   iso(tgl),
		"sisa_pokok":          q.SisaPokok,
		"jasa_bulan_berjalan": q.JasaBulanBerjalan,
		"tunggakan_jasa":      q.TunggakanJasa,
		"denda_terutang":      q.DendaTerutang,
		"biaya_admin":         q.BiayaAdmin,
		"jasa_dibebaskan":     q.JasaDibebaskan,
		"total_pelunasan":     q.TotalPelunasan,
	}, keterangan); err != nil {
		return 0, "", err
	}

	if err := tx.Commit(); err != nil {
		return 0, "", err
	}
	return int(bayarID), "", nil
}
