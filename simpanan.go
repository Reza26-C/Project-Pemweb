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

// ===== Modul C: simpanan (FR-C01 s.d. FR-C09, BR-01 s.d. BR-06) =====

type TransaksiSimpanan struct {
	ID           int
	NomorBukti   string
	AnggotaID    int
	NomorAnggota string
	NamaAnggota  string
	Departemen   string
	Jenis        string // POKOK, WAJIB, SUKARELA
	Arah         string // SETOR, TARIK
	Periode      string // YYYY-MM
	Jumlah       int64
	Tanggal      time.Time
	Keterangan   string
	Status       string // VALID, BATAL
	AlasanBatal  string
	CreatedAt    time.Time
}

type FilterSimpanan struct {
	Q       string
	Jenis   string
	Arah    string
	Status  string
	Dari    string
	Sampai  string
	Halaman int
}

type HalamanSimpanan struct {
	Daftar        []TransaksiSimpanan
	Filter        FilterSimpanan
	Total         int
	Halaman       int
	JumlahHalaman int
	LinkPrev      template.URL
	LinkNext      template.URL
}

type AnggotaRingkasPilihan struct {
	ID    int
	Nomor string
	Nama  string
}

type InfoSimpananAnggota struct {
	Anggota          Anggota
	PokokSudah       bool
	SaldoPokok       int64
	SaldoWajib       int64
	SaldoSukarela    int64
	PeriodeBelum     []string
	PeriodePilihan   []string
}

type FormSimpanan struct {
	Pesan          string
	AnggotaList    []AnggotaRingkasPilihan
	Info           *InfoSimpananAnggota
	Param          ParameterBisnis
	AnggotaID      int
	Arah           string
	Jenis          string
	Periode        string
	Jumlah         int64
	Tanggal        time.Time
	Keterangan     string
}

type FormWajibMulti struct {
	Pesan          string
	AnggotaList    []AnggotaRingkasPilihan
	Info           *InfoSimpananAnggota
	Param          ParameterBisnis
	AnggotaID      int
	PeriodeTerpilih map[string]bool
	Tanggal        time.Time
	Keterangan     string
}

type HalamanKuitansiSimpanan struct {
	Transaksi TransaksiSimpanan
	Pokok     int64
	Wajib     int64
	Sukarela  int64
	Total     int64
}

type HalamanBukuSimpanan struct {
	Anggota      Anggota
	Pokok        int64
	Wajib        int64
	Sukarela     int64
	Total        int64
	Jenis        string
	Dari         string
	Sampai       string
	Mutasi       []MutasiSimpanan
	WajibTunggak []string
}

func simpananHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		f := FilterSimpanan{
			Q:       strings.TrimSpace(q.Get("q")),
			Jenis:   q.Get("jenis"),
			Arah:    q.Get("arah"),
			Status:  q.Get("status"),
			Dari:    q.Get("dari"),
			Sampai:  q.Get("sampai"),
			Halaman: nomorHalaman(r),
		}
		h, err := ambilDaftarSimpanan(r.Context(), db, f)
		if err != nil {
			handleError(w, err)
			return
		}
		render(w, r, tplSimpanan, h)
	}
}

func ambilDaftarSimpanan(ctx context.Context, db *sql.DB, f FilterSimpanan) (HalamanSimpanan, error) {
	h := HalamanSimpanan{Filter: f}

	where := "WHERE 1 = 1"
	var args []any
	if f.Q != "" {
		where += " AND (a.nama LIKE ? OR a.nomor_anggota LIKE ? OR s.nomor_bukti LIKE ?)"
		cari := "%" + f.Q + "%"
		args = append(args, cari, cari, cari)
	}
	if f.Jenis == "POKOK" || f.Jenis == "WAJIB" || f.Jenis == "SUKARELA" {
		where += " AND s.jenis = ?"
		args = append(args, f.Jenis)
	}
	if f.Arah == "SETOR" || f.Arah == "TARIK" {
		where += " AND s.arah = ?"
		args = append(args, f.Arah)
	}
	if f.Status == "VALID" || f.Status == "BATAL" {
		where += " AND s.status = ?"
		args = append(args, f.Status)
	}
	if f.Dari != "" {
		if t, err := parseTanggal(f.Dari); err == nil {
			where += " AND s.tanggal >= ?"
			args = append(args, iso(t))
		}
	}
	if f.Sampai != "" {
		if t, err := parseTanggal(f.Sampai); err == nil {
			where += " AND s.tanggal <= ?"
			args = append(args, iso(t))
		}
	}

	if err := db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM simpanan s JOIN anggota a ON a.id = s.anggota_id "+where, args...,
	).Scan(&h.Total); err != nil {
		return h, err
	}
	h.JumlahHalaman, h.Halaman = hitungHalaman(h.Total, f.Halaman)

	query := `SELECT s.id, COALESCE(s.nomor_bukti, ''), s.anggota_id, COALESCE(a.nomor_anggota, ''), a.nama, a.departemen,
		s.jenis, s.arah, COALESCE(s.periode, ''), s.jumlah, s.tanggal, s.keterangan, s.status, COALESCE(s.alasan_batal, ''), s.created_at
		FROM simpanan s JOIN anggota a ON a.id = s.anggota_id ` + where + `
		ORDER BY s.tanggal DESC, s.id DESC LIMIT ? OFFSET ?`

	argsDaftar := append([]any{}, args...)
	argsDaftar = append(argsDaftar, perHalaman, (h.Halaman-1)*perHalaman)

	rows, err := db.QueryContext(ctx, query, argsDaftar...)
	if err != nil {
		return h, err
	}
	defer rows.Close()

	for rows.Next() {
		var t TransaksiSimpanan
		if err := rows.Scan(&t.ID, &t.NomorBukti, &t.AnggotaID, &t.NomorAnggota, &t.NamaAnggota, &t.Departemen,
			&t.Jenis, &t.Arah, &t.Periode, &t.Jumlah, &t.Tanggal, &t.Keterangan, &t.Status, &t.AlasanBatal, &t.CreatedAt); err != nil {
			return h, err
		}
		h.Daftar = append(h.Daftar, t)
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
	if f.Arah != "" {
		filter.Set("arah", f.Arah)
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
		h.LinkPrev = linkHalaman("/simpanan", filter, h.Halaman-1)
	}
	if h.Halaman < h.JumlahHalaman {
		h.LinkNext = linkHalaman("/simpanan", filter, h.Halaman+1)
	}
	return h, nil
}

func ambilDaftarAnggotaAktif(ctx context.Context, db *sql.DB) ([]AnggotaRingkasPilihan, error) {
	rows, err := db.QueryContext(ctx,
		"SELECT id, COALESCE(nomor_anggota, ''), nama FROM anggota WHERE status = 'AKTIF' ORDER BY nomor_anggota, nama")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []AnggotaRingkasPilihan
	for rows.Next() {
		var a AnggotaRingkasPilihan
		if err := rows.Scan(&a.ID, &a.Nomor, &a.Nama); err != nil {
			return nil, err
		}
		list = append(list, a)
	}
	return list, rows.Err()
}

// ambilSaldoSimpananAnggota menghitung saldo valid per jenis simpanan seorang anggota.
func ambilSaldoSimpananAnggota(ctx context.Context, q queryer, anggotaID int) (pokok, wajib, sukarela int64, err error) {
	rows, err := q.QueryContext(ctx, `SELECT jenis, COALESCE(SUM(CASE arah WHEN 'SETOR' THEN jumlah ELSE -jumlah END), 0)
		FROM simpanan WHERE anggota_id = ? AND status = 'VALID' GROUP BY jenis`, anggotaID)
	if err != nil {
		return 0, 0, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var jenis string
		var saldo int64
		if err := rows.Scan(&jenis, &saldo); err != nil {
			return 0, 0, 0, err
		}
		switch jenis {
		case "POKOK":
			pokok = saldo
		case "WAJIB":
			wajib = saldo
		case "SUKARELA":
			sukarela = saldo
		}
	}
	return pokok, wajib, sukarela, rows.Err()
}

// daftarPeriodeWajibBelumBayar menghasilkan daftar YYYY-MM yang belum dibayar dari bulan daftar hingga bulan batas.
func daftarPeriodeWajibBelumBayar(ctx context.Context, q queryer, anggotaID int, tglDaftar, batasBulan time.Time) ([]string, error) {
	rows, err := q.QueryContext(ctx,
		"SELECT periode FROM simpanan WHERE anggota_id = ? AND jenis = 'WAJIB' AND status = 'VALID' AND periode IS NOT NULL", anggotaID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sudah := map[string]bool{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		sudah[p] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	awal := time.Date(tglDaftar.Year(), tglDaftar.Month(), 1, 0, 0, 0, 0, wib)
	akhir := time.Date(batasBulan.Year(), batasBulan.Month(), 1, 0, 0, 0, 0, wib)
	var hasil []string
	for cur := awal; !cur.After(akhir); cur = cur.AddDate(0, 1, 0) {
		ym := cur.Format("2006-01")
		if !sudah[ym] {
			hasil = append(hasil, ym)
		}
	}
	return hasil, nil
}

func ambilInfoSimpananAnggota(ctx context.Context, db *sql.DB, anggotaID int) (*InfoSimpananAnggota, error) {
	a, err := getAnggotaById(ctx, db, anggotaID)
	if err != nil {
		return nil, err
	}
	pokok, wajib, sukarela, err := ambilSaldoSimpananAnggota(ctx, db, anggotaID)
	if err != nil {
		return nil, err
	}
	var adaPokok int
	if err := db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM simpanan WHERE anggota_id = ? AND jenis = 'POKOK' AND status = 'VALID'", anggotaID,
	).Scan(&adaPokok); err != nil {
		return nil, err
	}

	sekarang := tanggalHariIniWIB()
	belum, err := daftarPeriodeWajibBelumBayar(ctx, db, anggotaID, a.TanggalDaftar, sekarang)
	if err != nil {
		return nil, err
	}
	// Untuk pilihan formulir, tampilkan periode belum dibayar sampai 3 bulan ke depan
	pilihan, err := daftarPeriodeWajibBelumBayar(ctx, db, anggotaID, a.TanggalDaftar, sekarang.AddDate(0, 3, 0))
	if err != nil {
		return nil, err
	}

	return &InfoSimpananAnggota{
		Anggota:        a,
		PokokSudah:     adaPokok > 0,
		SaldoPokok:     pokok,
		SaldoWajib:     wajib,
		SaldoSukarela:  sukarela,
		PeriodeBelum:   belum,
		PeriodePilihan: pilihan,
	}, nil
}

func simpananFormHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		pb, err := ambilParameterBisnis(r.Context(), db)
		if err != nil {
			handleError(w, err)
			return
		}
		anggotaList, err := ambilDaftarAnggotaAktif(r.Context(), db)
		if err != nil {
			handleError(w, err)
			return
		}

		arah := q.Get("arah")
		if arah != "TARIK" {
			arah = "SETOR"
		}
		jenis := q.Get("jenis")
		if jenis != "POKOK" && jenis != "WAJIB" && jenis != "SUKARELA" {
			if arah == "TARIK" {
				jenis = "SUKARELA"
			} else {
				jenis = "WAJIB"
			}
		}

		var jumlah int64
		if arah == "SETOR" {
			switch jenis {
			case "POKOK":
				jumlah = pb.SimpananPokok
			case "WAJIB":
				jumlah = pb.SimpananWajib
			}
		}

		anggotaID, _ := strconv.Atoi(q.Get("anggota_id"))
		var info *InfoSimpananAnggota
		periode := time.Now().In(wib).Format("2006-01")
		if anggotaID > 0 {
			info, err = ambilInfoSimpananAnggota(r.Context(), db, anggotaID)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				handleError(w, err)
				return
			}
			if info != nil && len(info.PeriodePilihan) > 0 {
				periode = info.PeriodePilihan[0]
			}
		}

		render(w, r, tplSimpananForm, FormSimpanan{
			AnggotaList: anggotaList,
			Info:        info,
			Param:       pb,
			AnggotaID:   anggotaID,
			Arah:        arah,
			Jenis:       jenis,
			Periode:     periode,
			Jumlah:      jumlah,
			Tanggal:     tanggalHariIniWIB(),
		})
	}
}

func simpananSimpanHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		pb, err := ambilParameterBisnis(ctx, db)
		if err != nil {
			handleError(w, err)
			return
		}
		anggotaList, err := ambilDaftarAnggotaAktif(ctx, db)
		if err != nil {
			handleError(w, err)
			return
		}

		anggotaID, _ := strconv.Atoi(r.PostFormValue("anggota_id"))
		arah := r.PostFormValue("arah")
		jenis := r.PostFormValue("jenis")
		periode := strings.TrimSpace(r.PostFormValue("periode"))
		jumlah, errJumlah := parseAngka(r.PostFormValue("jumlah"))
		tgl, errTgl := parseTanggal(r.PostFormValue("tanggal"))
		keterangan := strings.TrimSpace(r.PostFormValue("keterangan"))

		var info *InfoSimpananAnggota
		if anggotaID > 0 {
			info, _ = ambilInfoSimpananAnggota(ctx, db, anggotaID)
		}
		form := FormSimpanan{
			AnggotaList: anggotaList,
			Info:        info,
			Param:       pb,
			AnggotaID:   anggotaID,
			Arah:        arah,
			Jenis:       jenis,
			Periode:     periode,
			Jumlah:      jumlah,
			Tanggal:     tgl,
			Keterangan:  keterangan,
		}
		kirimError := func(kode int, pesan string) {
			form.Pesan = pesan
			w.WriteHeader(kode)
			render(w, r, tplSimpananForm, form)
		}

		if anggotaID <= 0 {
			kirimError(http.StatusBadRequest, "Pilih anggota terlebih dahulu")
			return
		}
		if arah != "SETOR" && arah != "TARIK" {
			kirimError(http.StatusBadRequest, "Jenis transaksi harus SETOR atau TARIK")
			return
		}
		if jenis != "POKOK" && jenis != "WAJIB" && jenis != "SUKARELA" {
			kirimError(http.StatusBadRequest, "Jenis simpanan tidak valid")
			return
		}
		if errTgl != nil || tgl.IsZero() {
			kirimError(http.StatusBadRequest, "Tanggal transaksi wajib diisi dengan benar")
			return
		}
		if errJumlah != nil || jumlah <= 0 {
			kirimError(http.StatusBadRequest, "Jumlah transaksi harus lebih dari nol")
			return
		}
		if arah == "TARIK" && (jenis == "POKOK" || jenis == "WAJIB") {
			kirimError(http.StatusBadRequest, "Simpanan pokok dan simpanan wajib tidak dapat ditarik selama anggota aktif (BR-05)")
			return
		}
		if arah == "SETOR" && jenis == "WAJIB" {
			if _, err := time.Parse("2006-01", periode); err != nil {
				kirimError(http.StatusBadRequest, "Periode simpanan wajib harus berformat YYYY-MM (contoh: 2026-11)")
				return
			}
		}

		id, pesanBisnis, err := prosesTransaksiSimpanan(ctx, db, penggunaDariRequest(r), pb, anggotaID, arah, jenis, periode, jumlah, tgl, keterangan)
		if pesanBisnis != "" {
			kirimError(http.StatusConflict, pesanBisnis)
			return
		}
		if err != nil {
			handleError(w, err)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/simpanan/%d/kuitansi", id), http.StatusSeeOther)
	}
}

func prosesTransaksiSimpanan(ctx context.Context, db *sql.DB, pelaku *Pengguna, pb ParameterBisnis, anggotaID int, arah, jenis, periode string, jumlah int64, tgl time.Time, keterangan string) (int, string, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, "", err
	}
	defer tx.Rollback()

	var statusAnggota string
	if err := tx.QueryRowContext(ctx, "SELECT status FROM anggota WHERE id = ? FOR UPDATE", anggotaID).Scan(&statusAnggota); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, "Anggota tidak ditemukan", nil
		}
		return 0, "", err
	}
	if statusAnggota != "AKTIF" {
		return 0, "Anggota berstatus KELUAR tidak dapat melakukan transaksi simpanan", nil
	}

	var periodeSQL any = nil
	if arah == "SETOR" {
		switch jenis {
		case "POKOK":
			if jumlah != pb.SimpananPokok {
				return 0, fmt.Sprintf("Nominal simpanan pokok harus tepat %s (BR-01)", rupiah(pb.SimpananPokok)), nil
			}
			var n int
			if err := tx.QueryRowContext(ctx,
				"SELECT COUNT(*) FROM simpanan WHERE anggota_id = ? AND jenis = 'POKOK' AND status = 'VALID'", anggotaID,
			).Scan(&n); err != nil {
				return 0, "", err
			}
			if n > 0 {
				return 0, "Anggota sudah memiliki simpanan pokok yang berstatus VALID (BR-01)", nil
			}
		case "WAJIB":
			if jumlah != pb.SimpananWajib {
				return 0, fmt.Sprintf("Nominal simpanan wajib per periode harus tepat %s (BR-02)", rupiah(pb.SimpananWajib)), nil
			}
			var n int
			if err := tx.QueryRowContext(ctx,
				"SELECT COUNT(*) FROM simpanan WHERE anggota_id = ? AND jenis = 'WAJIB' AND periode = ? AND status = 'VALID'", anggotaID, periode,
			).Scan(&n); err != nil {
				return 0, "", err
			}
			if n > 0 {
				return 0, fmt.Sprintf("Simpanan wajib untuk periode %s sudah tercatat (BR-02)", periode), nil
			}
			periodeSQL = periode
		}
	} else {
		// TARIK hanya SUKARELA, kunci saldo anggota via row lock anggota di atas (FR-C04)
		var saldoSukarela int64
		if err := tx.QueryRowContext(ctx,
			"SELECT COALESCE(SUM(CASE arah WHEN 'SETOR' THEN jumlah ELSE -jumlah END), 0) FROM simpanan WHERE anggota_id = ? AND jenis = 'SUKARELA' AND status = 'VALID'",
			anggotaID,
		).Scan(&saldoSukarela); err != nil {
			return 0, "", err
		}
		if jumlah > saldoSukarela {
			return 0, fmt.Sprintf("Penarikan melebihi saldo simpanan sukarela (%s) (BR-04)", rupiah(saldoSukarela)), nil
		}
	}

	res, err := tx.ExecContext(ctx,
		"INSERT INTO simpanan (anggota_id, jenis, arah, periode, jumlah, tanggal, keterangan, status, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, 'VALID', ?)",
		anggotaID, jenis, arah, periodeSQL, jumlah, iso(tgl), keterangan, time.Now(),
	)
	if err != nil {
		return 0, "", err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, "", err
	}
	nomorBukti := fmt.Sprintf("SMP-%s-%04d", tgl.Format("200601"), id)
	if _, err := tx.ExecContext(ctx, "UPDATE simpanan SET nomor_bukti = ? WHERE id = ?", nomorBukti, id); err != nil {
		return 0, "", err
	}

	if err := catatAudit(ctx, tx, pelaku, "TAMBAH", "simpanan", int(id), nil, map[string]any{
		"nomor_bukti": nomorBukti,
		"anggota_id":  anggotaID,
		"jenis":       jenis,
		"arah":        arah,
		"periode":     periode,
		"jumlah":      jumlah,
		"tanggal":     iso(tgl),
	}, keterangan); err != nil {
		return 0, "", err
	}
	if err := tx.Commit(); err != nil {
		return 0, "", err
	}
	return int(id), "", nil
}

// ===== Setor simpanan wajib beberapa periode sekaligus (FR-C03) =====

func wajibMultiFormHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		pb, err := ambilParameterBisnis(ctx, db)
		if err != nil {
			handleError(w, err)
			return
		}
		anggotaList, err := ambilDaftarAnggotaAktif(ctx, db)
		if err != nil {
			handleError(w, err)
			return
		}

		anggotaID, _ := strconv.Atoi(r.URL.Query().Get("anggota_id"))
		var info *InfoSimpananAnggota
		if anggotaID > 0 {
			info, err = ambilInfoSimpananAnggota(ctx, db, anggotaID)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				handleError(w, err)
				return
			}
		}

		render(w, r, tplSimpananMulti, FormWajibMulti{
			AnggotaList:     anggotaList,
			Info:            info,
			Param:           pb,
			AnggotaID:       anggotaID,
			PeriodeTerpilih: map[string]bool{},
			Tanggal:         tanggalHariIniWIB(),
		})
	}
}

func wajibMultiSimpanHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Input tidak valid", http.StatusBadRequest)
			return
		}
		pb, err := ambilParameterBisnis(ctx, db)
		if err != nil {
			handleError(w, err)
			return
		}
		anggotaList, err := ambilDaftarAnggotaAktif(ctx, db)
		if err != nil {
			handleError(w, err)
			return
		}

		anggotaID, _ := strconv.Atoi(r.PostFormValue("anggota_id"))
		periodes := r.PostForm["periode"]
		tgl, errTgl := parseTanggal(r.PostFormValue("tanggal"))
		keterangan := strings.TrimSpace(r.PostFormValue("keterangan"))

		terpilih := map[string]bool{}
		var daftarPeriode []string
		for _, p := range periodes {
			p = strings.TrimSpace(p)
			if p != "" && !terpilih[p] {
				terpilih[p] = true
				daftarPeriode = append(daftarPeriode, p)
			}
		}

		var info *InfoSimpananAnggota
		if anggotaID > 0 {
			info, _ = ambilInfoSimpananAnggota(ctx, db, anggotaID)
		}
		form := FormWajibMulti{
			AnggotaList:     anggotaList,
			Info:            info,
			Param:           pb,
			AnggotaID:       anggotaID,
			PeriodeTerpilih: terpilih,
			Tanggal:         tgl,
			Keterangan:      keterangan,
		}
		kirimError := func(kode int, pesan string) {
			form.Pesan = pesan
			w.WriteHeader(kode)
			render(w, r, tplSimpananMulti, form)
		}

		if anggotaID <= 0 {
			kirimError(http.StatusBadRequest, "Pilih anggota terlebih dahulu")
			return
		}
		if errTgl != nil || tgl.IsZero() {
			kirimError(http.StatusBadRequest, "Tanggal transaksi wajib diisi dengan benar")
			return
		}
		if len(daftarPeriode) == 0 {
			kirimError(http.StatusBadRequest, "Pilih minimal satu periode simpanan wajib")
			return
		}
		for _, p := range daftarPeriode {
			if _, err := time.Parse("2006-01", p); err != nil {
				kirimError(http.StatusBadRequest, fmt.Sprintf("Format periode %q tidak valid", p))
				return
			}
		}

		pesanBisnis, err := prosesWajibMulti(ctx, db, penggunaDariRequest(r), pb, anggotaID, daftarPeriode, tgl, keterangan)
		if pesanBisnis != "" {
			kirimError(http.StatusConflict, pesanBisnis)
			return
		}
		if err != nil {
			handleError(w, err)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/anggota/%d", anggotaID), http.StatusSeeOther)
	}
}

func prosesWajibMulti(ctx context.Context, db *sql.DB, pelaku *Pengguna, pb ParameterBisnis, anggotaID int, daftarPeriode []string, tgl time.Time, keterangan string) (string, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	var statusAnggota string
	if err := tx.QueryRowContext(ctx, "SELECT status FROM anggota WHERE id = ? FOR UPDATE", anggotaID).Scan(&statusAnggota); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "Anggota tidak ditemukan", nil
		}
		return "", err
	}
	if statusAnggota != "AKTIF" {
		return "Anggota berstatus KELUAR tidak dapat menyetor simpanan", nil
	}

	now := time.Now()
	for _, p := range daftarPeriode {
		var n int
		if err := tx.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM simpanan WHERE anggota_id = ? AND jenis = 'WAJIB' AND periode = ? AND status = 'VALID'", anggotaID, p,
		).Scan(&n); err != nil {
			return "", err
		}
		if n > 0 {
			return fmt.Sprintf("Simpanan wajib periode %s sudah dibayar sebelumnya", p), nil
		}

		ket := keterangan
		if ket == "" {
			ket = "Setoran simpanan wajib periode " + p
		}
		res, err := tx.ExecContext(ctx,
			"INSERT INTO simpanan (anggota_id, jenis, arah, periode, jumlah, tanggal, keterangan, status, created_at) VALUES (?, 'WAJIB', 'SETOR', ?, ?, ?, ?, 'VALID', ?)",
			anggotaID, p, pb.SimpananWajib, iso(tgl), ket, now,
		)
		if err != nil {
			return "", err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return "", err
		}
		nomorBukti := fmt.Sprintf("SMP-%s-%04d", tgl.Format("200601"), id)
		if _, err := tx.ExecContext(ctx, "UPDATE simpanan SET nomor_bukti = ? WHERE id = ?", nomorBukti, id); err != nil {
			return "", err
		}
		if err := catatAudit(ctx, tx, pelaku, "TAMBAH", "simpanan", int(id), nil, map[string]any{
			"nomor_bukti": nomorBukti,
			"anggota_id":  anggotaID,
			"jenis":       "WAJIB",
			"periode":     p,
			"jumlah":      pb.SimpananWajib,
		}, ket); err != nil {
			return "", err
		}
	}
	return "", tx.Commit()
}

// ===== Pembatalan transaksi simpanan (FR-C07, BR-06) =====

func simpananBatalHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		alasan := strings.TrimSpace(r.PostFormValue("alasan"))
		if alasan == "" {
			http.Error(w, "Alasan pembatalan wajib diisi", http.StatusBadRequest)
			return
		}

		anggotaID, pesanBisnis, err := batalkanSimpanan(r.Context(), db, penggunaDariRequest(r), id, alasan)
		if pesanBisnis != "" {
			if anggotaID > 0 {
				tampilDetail(w, r, db, anggotaID, pesanBisnis, http.StatusConflict)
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
		http.Redirect(w, r, fmt.Sprintf("/anggota/%d", anggotaID), http.StatusSeeOther)
	}
}

func batalkanSimpanan(ctx context.Context, db *sql.DB, pelaku *Pengguna, id int, alasan string) (int, string, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, "", err
	}
	defer tx.Rollback()

	var s TransaksiSimpanan
	var periode sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT id, COALESCE(nomor_bukti, ''), anggota_id, jenis, arah, periode, jumlah, tanggal, status
		FROM simpanan WHERE id = ? FOR UPDATE`, id).Scan(
		&s.ID, &s.NomorBukti, &s.AnggotaID, &s.Jenis, &s.Arah, &periode, &s.Jumlah, &s.Tanggal, &s.Status,
	)
	if err != nil {
		return 0, "", err
	}
	s.Periode = periode.String

	if s.Status == "BATAL" {
		return s.AnggotaID, "Transaksi simpanan ini sudah dibatalkan", nil
	}

	// Kunci baris anggota agar saldo sukarela tidak berubah saat dicek
	var dummy int
	if err := tx.QueryRowContext(ctx, "SELECT id FROM anggota WHERE id = ? FOR UPDATE", s.AnggotaID).Scan(&dummy); err != nil {
		return s.AnggotaID, "", err
	}

	if s.Jenis == "SUKARELA" && s.Arah == "SETOR" {
		var saldoSukarela int64
		if err := tx.QueryRowContext(ctx,
			"SELECT COALESCE(SUM(CASE arah WHEN 'SETOR' THEN jumlah ELSE -jumlah END), 0) FROM simpanan WHERE anggota_id = ? AND jenis = 'SUKARELA' AND status = 'VALID'",
			s.AnggotaID,
		).Scan(&saldoSukarela); err != nil {
			return s.AnggotaID, "", err
		}
		if saldoSukarela-s.Jumlah < 0 {
			return s.AnggotaID, "Pembatalan ditolak: akan menyebabkan saldo simpanan sukarela negatif (BR-06)", nil
		}
	}

	if _, err := tx.ExecContext(ctx,
		"UPDATE simpanan SET status = 'BATAL', alasan_batal = ? WHERE id = ?", alasan, id,
	); err != nil {
		return s.AnggotaID, "", err
	}

	sesudah := s
	sesudah.Status = "BATAL"
	sesudah.AlasanBatal = alasan
	if err := catatAudit(ctx, tx, pelaku, "BATAL", "simpanan", id, s, sesudah, alasan); err != nil {
		return s.AnggotaID, "", err
	}
	return s.AnggotaID, "", tx.Commit()
}

// ===== Kuitansi simpanan (FR-C09) =====

func simpananKuitansiHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		var t TransaksiSimpanan
		err = db.QueryRowContext(r.Context(), `SELECT s.id, COALESCE(s.nomor_bukti, ''), s.anggota_id,
			COALESCE(a.nomor_anggota, ''), a.nama, a.departemen, s.jenis, s.arah, COALESCE(s.periode, ''),
			s.jumlah, s.tanggal, s.keterangan, s.status, COALESCE(s.alasan_batal, ''), s.created_at
			FROM simpanan s JOIN anggota a ON a.id = s.anggota_id WHERE s.id = ?`, id).Scan(
			&t.ID, &t.NomorBukti, &t.AnggotaID, &t.NomorAnggota, &t.NamaAnggota, &t.Departemen,
			&t.Jenis, &t.Arah, &t.Periode, &t.Jumlah, &t.Tanggal, &t.Keterangan, &t.Status, &t.AlasanBatal, &t.CreatedAt,
		)
		if err != nil {
			handleError(w, err)
			return
		}
		pokok, wajib, sukarela, err := ambilSaldoSimpananAnggota(r.Context(), db, t.AnggotaID)
		if err != nil {
			handleError(w, err)
			return
		}
		render(w, r, tplSimpananKuitansi, HalamanKuitansiSimpanan{
			Transaksi: t,
			Pokok:     pokok,
			Wajib:     wajib,
			Sukarela:  sukarela,
			Total:     pokok + wajib + sukarela,
		})
	}
}

// ===== Buku simpanan per anggota (FR-C06, FR-C08) =====

func anggotaBukuHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		jenis := q.Get("jenis")
		dari := q.Get("dari")
		sampai := q.Get("sampai")

		a, err := getAnggotaById(r.Context(), db, id)
		if err != nil {
			handleError(w, err)
			return
		}
		pokok, wajib, sukarela, err := ambilSaldoSimpananAnggota(r.Context(), db, id)
		if err != nil {
			handleError(w, err)
			return
		}

		rows, err := db.QueryContext(r.Context(), `SELECT id, tanggal, COALESCE(nomor_bukti, ''), jenis, arah, COALESCE(periode, ''), jumlah, keterangan, status, COALESCE(alasan_batal, '')
			FROM simpanan WHERE anggota_id = ? ORDER BY tanggal, id`, id)
		if err != nil {
			handleError(w, err)
			return
		}
		defer rows.Close()

		var tglDari, tglSampai time.Time
		if dari != "" {
			tglDari, _ = parseTanggal(dari)
		}
		if sampai != "" {
			tglSampai, _ = parseTanggal(sampai)
		}

		var saldoBerjalan int64
		var mutasi []MutasiSimpanan
		for rows.Next() {
			var m MutasiSimpanan
			if err := rows.Scan(&m.ID, &m.Tanggal, &m.NomorBukti, &m.Jenis, &m.Arah, &m.Periode, &m.Jumlah, &m.Keterangan, &m.Status, &m.AlasanBatal); err != nil {
				handleError(w, err)
				return
			}
			// Saldo berjalan dihitung kronologis atas transaksi VALID; jika filter jenis dipilih, hitung saldo berjalan jenis itu
			cocokJenis := jenis == "" || m.Jenis == jenis
			if m.Status == "VALID" && cocokJenis {
				if m.Arah == "SETOR" {
					saldoBerjalan += m.Jumlah
				} else {
					saldoBerjalan -= m.Jumlah
				}
			}
			m.Saldo = saldoBerjalan

			if !cocokJenis {
				continue
			}
			if !tglDari.IsZero() && normalTanggal(m.Tanggal).Before(normalTanggal(tglDari)) {
				continue
			}
			if !tglSampai.IsZero() && normalTanggal(m.Tanggal).After(normalTanggal(tglSampai)) {
				continue
			}
			mutasi = append(mutasi, m)
		}
		if err := rows.Err(); err != nil {
			handleError(w, err)
			return
		}

		belum, err := daftarPeriodeWajibBelumBayar(r.Context(), db, id, a.TanggalDaftar, tanggalHariIniWIB())
		if err != nil {
			handleError(w, err)
			return
		}

		render(w, r, tplSimpananBuku, HalamanBukuSimpanan{
			Anggota:      a,
			Pokok:        pokok,
			Wajib:        wajib,
			Sukarela:     sukarela,
			Total:        pokok + wajib + sukarela,
			Jenis:        jenis,
			Dari:         dari,
			Sampai:       sampai,
			Mutasi:       mutasi,
			WajibTunggak: belum,
		})
	}
}
