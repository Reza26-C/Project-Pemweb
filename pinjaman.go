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

// ===== Modul D & E: pengajuan, pencairan pinjaman, dan jadwal angsuran =====

type Pinjaman struct {
	ID                 int
	NoPinjaman         string
	AnggotaID          int
	NomorAnggota       string
	NamaAnggota        string
	Departemen         string
	JumlahPinjaman     int64
	TenorBulan         int
	Tujuan             string
	BatasPinjaman      int64
	TarifJasaPersen    float64
	DendaPerHari       int64
	BiayaAdminPersen   float64
	Status             string
	AlasanStatus       string
	TanggalPengajuan   time.Time
	DisetujuiOleh      int
	NamaPenyetuju      string
	TanggalDisetujui   time.Time
	TanggalPencairan   time.Time
	MetodePencairan    string
	ReferensiPencairan string
	TanggalLunas       time.Time
	JenisPelunasan     string
	CreatedAt          time.Time
}

type PinjamanRingkas struct {
	Pinjaman
	SisaPokok int64
}

type FilterPinjaman struct {
	Q       string
	Status  string
	Dari    string
	Sampai  string
	Halaman int
}

type HalamanPinjaman struct {
	Daftar        []PinjamanRingkas
	Filter        FilterPinjaman
	Total         int
	Halaman       int
	JumlahHalaman int
	LinkPrev      template.URL
	LinkNext      template.URL
}

type InfoBatasAnggota struct {
	Anggota        Anggota
	PokokLengkap   bool
	SimpananPokok  int64
	SimpananWajib  int64
	TotalDasar     int64
	BatasPinjaman  int64
	PinjamanAktif  string
}

type FormPinjaman struct {
	Pesan            string
	AnggotaList      []AnggotaRingkasPilihan
	Info             *InfoBatasAnggota
	Param            ParameterBisnis
	AnggotaID        int
	Jumlah           int64
	Tenor            int
	Tujuan           string
	TanggalPengajuan time.Time
	Simulasi         []BarisJadwal
	PokokBulan       int64
	JasaBulan        int64
	AngsuranBulan    int64
	TotalJasa        int64
	TotalBayar       int64
}

type HalamanSimulasi struct {
	Param         ParameterBisnis
	Jumlah        int64
	Tenor         int
	Tanggal       time.Time
	PokokBulan    int64
	JasaBulan     int64
	AngsuranBulan int64
	TotalJasa     int64
	TotalBayar    int64
	Jadwal        []BarisJadwal
	Pesan         string
}

type PembayaranRingkas struct {
	ID          int
	NoBukti     string
	Jenis       string
	Tanggal     time.Time
	Jumlah      int64
	Metode      string
	Keterangan  string
	Status      string
	AlasanBatal string
	TotalDenda  int64
	TotalJasa   int64
	TotalPokok  int64
	TotalAdmin  int64
}

type DetailPinjaman struct {
	Pinjaman         Pinjaman
	Ringkasan        RingkasanPinjaman
	Pembayaran       []PembayaranRingkas
	IDBayarTerbaru   int
	KuotasiInfo      *KuotasiPelunasan
	Pesan            string
}

type FormCairkan struct {
	Pinjaman  Pinjaman
	Tanggal   time.Time
	Metode    string
	Referensi string
	Jadwal    []BarisJadwal
	TotalJasa int64
	TotalAll  int64
	Pesan     string
}

func getPinjamanById(ctx context.Context, q executor, id int) (Pinjaman, error) {
	var p Pinjaman
	var alasan, metode, referensi, jenisPelunasan, namaPenyetuju sql.NullString
	var disetujuiOleh sql.NullInt64
	var tglSetuju, tglCair, tglLunas sql.NullTime

	err := q.QueryRowContext(ctx, `SELECT p.id, COALESCE(p.no_pinjaman, ''), p.anggota_id,
		COALESCE(a.nomor_anggota, ''), a.nama, a.departemen,
		p.jumlah_pinjaman, p.tenor_bulan, p.tujuan, p.batas_pinjaman,
		p.tarif_jasa_persen, p.denda_per_hari, p.biaya_admin_persen,
		p.status, p.alasan_status, p.tanggal_pengajuan,
		p.disetujui_oleh, COALESCE(u.nama, ''), p.tanggal_disetujui,
		p.tanggal_pencairan, p.metode_pencairan, p.referensi_pencairan,
		p.tanggal_lunas, p.jenis_pelunasan, p.created_at
		FROM pinjaman p
		JOIN anggota a ON a.id = p.anggota_id
		LEFT JOIN pengguna u ON u.id = p.disetujui_oleh
		WHERE p.id = ?`, id).Scan(
		&p.ID, &p.NoPinjaman, &p.AnggotaID,
		&p.NomorAnggota, &p.NamaAnggota, &p.Departemen,
		&p.JumlahPinjaman, &p.TenorBulan, &p.Tujuan, &p.BatasPinjaman,
		&p.TarifJasaPersen, &p.DendaPerHari, &p.BiayaAdminPersen,
		&p.Status, &alasan, &p.TanggalPengajuan,
		&disetujuiOleh, &namaPenyetuju, &tglSetuju,
		&tglCair, &metode, &referensi,
		&tglLunas, &jenisPelunasan, &p.CreatedAt,
	)
	if err != nil {
		return p, err
	}
	p.AlasanStatus = alasan.String
	p.DisetujuiOleh = int(disetujuiOleh.Int64)
	p.NamaPenyetuju = namaPenyetuju.String
	p.TanggalDisetujui = tglSetuju.Time
	p.TanggalPencairan = tglCair.Time
	p.MetodePencairan = metode.String
	p.ReferensiPencairan = referensi.String
	p.TanggalLunas = tglLunas.Time
	p.JenisPelunasan = jenisPelunasan.String
	return p, nil
}

func ambilJadwalPinjaman(ctx context.Context, q queryer, pinjamanID int) ([]BarisJadwal, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, pinjaman_id, angsuran_ke, tanggal_jatuh_tempo,
		pokok, jasa, pokok_terbayar, jasa_terbayar, denda_terbayar, jasa_dibebaskan, tanggal_lunas, status
		FROM jadwal_angsuran WHERE pinjaman_id = ? ORDER BY angsuran_ke ASC`, pinjamanID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []BarisJadwal
	for rows.Next() {
		var b BarisJadwal
		var tglLunas sql.NullTime
		if err := rows.Scan(&b.ID, &b.PinjamanID, &b.AngsuranKe, &b.TanggalJatuhTempo,
			&b.Pokok, &b.Jasa, &b.PokokTerbayar, &b.JasaTerbayar, &b.DendaTerbayar, &b.JasaDibebaskan, &tglLunas, &b.Status); err != nil {
			return nil, err
		}
		if tglLunas.Valid {
			b.TanggalLunas = tglLunas.Time
		}
		list = append(list, b)
	}
	return list, rows.Err()
}

// hitungInfoBatasAnggota menghitung batas pinjaman 3x (pokok + wajib), kelengkapan pokok, dan pinjaman terbuka (BR-08, BR-09).
func hitungInfoBatasAnggota(ctx context.Context, db queryer, ex executor, anggotaID int, pengali int64) (*InfoBatasAnggota, error) {
	a, err := getAnggotaById(ctx, ex, anggotaID)
	if err != nil {
		return nil, err
	}
	pokok, wajib, _, err := ambilSaldoSimpananAnggota(ctx, db, anggotaID)
	if err != nil {
		return nil, err
	}
	var adaPokok int
	if err := ex.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM simpanan WHERE anggota_id = ? AND jenis = 'POKOK' AND status = 'VALID'", anggotaID,
	).Scan(&adaPokok); err != nil {
		return nil, err
	}
	var noTerbuka sql.NullString
	err = ex.QueryRowContext(ctx,
		"SELECT COALESCE(no_pinjaman, CONCAT('#', id)) FROM pinjaman WHERE anggota_id = ? AND status IN ('DIAJUKAN', 'DISETUJUI', 'AKTIF') LIMIT 1",
		anggotaID,
	).Scan(&noTerbuka)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	dasar := pokok + wajib
	return &InfoBatasAnggota{
		Anggota:       a,
		PokokLengkap:  adaPokok > 0,
		SimpananPokok: pokok,
		SimpananWajib: wajib,
		TotalDasar:    dasar,
		BatasPinjaman: pengali * dasar,
		PinjamanAktif: noTerbuka.String,
	}, nil
}

// ===== Daftar pinjaman (FR-D07) =====

func pinjamanHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		f := FilterPinjaman{
			Q:       strings.TrimSpace(q.Get("q")),
			Status:  q.Get("status"),
			Dari:    q.Get("dari"),
			Sampai:  q.Get("sampai"),
			Halaman: nomorHalaman(r),
		}
		h, err := ambilDaftarPinjaman(r.Context(), db, f)
		if err != nil {
			handleError(w, err)
			return
		}
		render(w, r, tplPinjaman, h)
	}
}

func ambilDaftarPinjaman(ctx context.Context, db *sql.DB, f FilterPinjaman) (HalamanPinjaman, error) {
	h := HalamanPinjaman{Filter: f}

	where := "WHERE 1 = 1"
	var args []any
	if f.Q != "" {
		where += " AND (a.nama LIKE ? OR a.nomor_anggota LIKE ? OR p.no_pinjaman LIKE ?)"
		cari := "%" + f.Q + "%"
		args = append(args, cari, cari, cari)
	}
	switch f.Status {
	case "DIAJUKAN", "DISETUJUI", "DITOLAK", "DIBATALKAN", "AKTIF", "LUNAS":
		where += " AND p.status = ?"
		args = append(args, f.Status)
	}
	if f.Dari != "" {
		if t, err := parseTanggal(f.Dari); err == nil {
			where += " AND p.tanggal_pengajuan >= ?"
			args = append(args, iso(t))
		}
	}
	if f.Sampai != "" {
		if t, err := parseTanggal(f.Sampai); err == nil {
			where += " AND p.tanggal_pengajuan <= ?"
			args = append(args, iso(t))
		}
	}

	if err := db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM pinjaman p JOIN anggota a ON a.id = p.anggota_id "+where, args...,
	).Scan(&h.Total); err != nil {
		return h, err
	}
	h.JumlahHalaman, h.Halaman = hitungHalaman(h.Total, f.Halaman)

	query := `SELECT p.id, COALESCE(p.no_pinjaman, ''), p.anggota_id, COALESCE(a.nomor_anggota, ''), a.nama, a.departemen,
		p.jumlah_pinjaman, p.tenor_bulan, p.tujuan, p.status, p.tanggal_pengajuan, p.tanggal_pencairan,
		CASE
			WHEN p.status = 'AKTIF' THEN COALESCE((SELECT SUM(g.pokok - g.pokok_terbayar) FROM jadwal_angsuran g WHERE g.pinjaman_id = p.id), 0)
			WHEN p.status IN ('DIAJUKAN', 'DISETUJUI') THEN p.jumlah_pinjaman
			ELSE 0
		END AS sisa_pokok
		FROM pinjaman p JOIN anggota a ON a.id = p.anggota_id ` + where + `
		ORDER BY p.id DESC LIMIT ? OFFSET ?`

	argsDaftar := append([]any{}, args...)
	argsDaftar = append(argsDaftar, perHalaman, (h.Halaman-1)*perHalaman)

	rows, err := db.QueryContext(ctx, query, argsDaftar...)
	if err != nil {
		return h, err
	}
	defer rows.Close()

	for rows.Next() {
		var pr PinjamanRingkas
		var tglCair sql.NullTime
		if err := rows.Scan(&pr.ID, &pr.NoPinjaman, &pr.AnggotaID, &pr.NomorAnggota, &pr.NamaAnggota, &pr.Departemen,
			&pr.JumlahPinjaman, &pr.TenorBulan, &pr.Tujuan, &pr.Status, &pr.TanggalPengajuan, &tglCair, &pr.SisaPokok); err != nil {
			return h, err
		}
		if tglCair.Valid {
			pr.TanggalPencairan = tglCair.Time
		}
		h.Daftar = append(h.Daftar, pr)
	}
	if err := rows.Err(); err != nil {
		return h, err
	}

	filter := url.Values{}
	if f.Q != "" {
		filter.Set("q", f.Q)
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
		h.LinkPrev = linkHalaman("/pinjaman", filter, h.Halaman-1)
	}
	if h.Halaman < h.JumlahHalaman {
		h.LinkNext = linkHalaman("/pinjaman", filter, h.Halaman+1)
	}
	return h, nil
}

// ===== Kalkulator simulasi pinjaman (FR-D06) =====

func pinjamanSimulasiHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		pb, err := ambilParameterBisnis(r.Context(), db)
		if err != nil {
			handleError(w, err)
			return
		}

		q := r.URL.Query()
		jumlah, _ := parseAngka(q.Get("jumlah"))
		tenor, _ := strconv.Atoi(q.Get("tenor"))
		tgl := tanggalHariIniWIB()
		if s := q.Get("tanggal"); s != "" {
			if t, err := parseTanggal(s); err == nil {
				tgl = t
			}
		}

		if jumlah <= 0 {
			jumlah = 5000000
		}
		if tenor <= 0 {
			tenor = 12
		}

		h := HalamanSimulasi{
			Param:   pb,
			Jumlah:  jumlah,
			Tenor:   tenor,
			Tanggal: tgl,
		}
		if tenor < pb.TenorMin || tenor > pb.TenorMax {
			h.Pesan = fmt.Sprintf("Tenor harus antara %d sampai %d bulan", pb.TenorMin, pb.TenorMax)
		} else {
			h.Jadwal = buatJadwalAngsuran(jumlah, tenor, pb.TarifJasaPersen, tgl)
			if len(h.Jadwal) > 0 {
				h.PokokBulan = h.Jadwal[0].Pokok
				h.JasaBulan = h.Jadwal[0].Jasa
				h.AngsuranBulan = h.PokokBulan + h.JasaBulan
				for _, b := range h.Jadwal {
					h.TotalJasa += b.Jasa
				}
				h.TotalBayar = jumlah + h.TotalJasa
			}
		}
		render(w, r, tplPinjamanSimulasi, h)
	}
}

// ===== Pengajuan pinjaman (FR-D01, FR-D02) =====

func isiSimulasiForm(f *FormPinjaman) {
	if f.Jumlah <= 0 || f.Tenor <= 0 {
		return
	}
	tgl := f.TanggalPengajuan
	if tgl.IsZero() {
		tgl = tanggalHariIniWIB()
	}
	jadwal := buatJadwalAngsuran(f.Jumlah, f.Tenor, f.Param.TarifJasaPersen, tgl)
	if len(jadwal) > 0 {
		f.Simulasi = jadwal
		f.PokokBulan = jadwal[0].Pokok
		f.JasaBulan = jadwal[0].Jasa
		f.AngsuranBulan = f.PokokBulan + f.JasaBulan
		for _, b := range jadwal {
			f.TotalJasa += b.Jasa
		}
		f.TotalBayar = f.Jumlah + f.TotalJasa
	}
}

func pinjamanFormHandler(db *sql.DB) http.HandlerFunc {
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

		q := r.URL.Query()
		anggotaID, _ := strconv.Atoi(q.Get("anggota_id"))
		jumlah, _ := parseAngka(q.Get("jumlah"))
		tenor, _ := strconv.Atoi(q.Get("tenor"))
		if tenor == 0 {
			tenor = 12
		}

		var info *InfoBatasAnggota
		if anggotaID > 0 {
			info, err = hitungInfoBatasAnggota(ctx, db, db, anggotaID, pb.BatasPinjamanKali)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				handleError(w, err)
				return
			}
		}

		f := FormPinjaman{
			AnggotaList:      anggotaList,
			Info:             info,
			Param:            pb,
			AnggotaID:        anggotaID,
			Jumlah:           jumlah,
			Tenor:            tenor,
			TanggalPengajuan: tanggalHariIniWIB(),
		}
		isiSimulasiForm(&f)
		render(w, r, tplPinjamanForm, f)
	}
}

func pinjamanSimpanHandler(db *sql.DB) http.HandlerFunc {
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
		jumlah, errJumlah := parseAngka(r.PostFormValue("jumlah"))
		tenor, errTenor := strconv.Atoi(strings.TrimSpace(r.PostFormValue("tenor")))
		tujuan := strings.TrimSpace(r.PostFormValue("tujuan"))
		tgl, errTgl := parseTanggal(r.PostFormValue("tanggal_pengajuan"))

		var info *InfoBatasAnggota
		if anggotaID > 0 {
			info, _ = hitungInfoBatasAnggota(ctx, db, db, anggotaID, pb.BatasPinjamanKali)
		}
		form := FormPinjaman{
			AnggotaList:      anggotaList,
			Info:             info,
			Param:            pb,
			AnggotaID:        anggotaID,
			Jumlah:           jumlah,
			Tenor:            tenor,
			Tujuan:           tujuan,
			TanggalPengajuan: tgl,
		}
		isiSimulasiForm(&form)

		kirimError := func(kode int, pesan string) {
			form.Pesan = pesan
			w.WriteHeader(kode)
			render(w, r, tplPinjamanForm, form)
		}

		if anggotaID <= 0 {
			kirimError(http.StatusBadRequest, "Pilih anggota terlebih dahulu")
			return
		}
		if errTgl != nil || tgl.IsZero() {
			kirimError(http.StatusBadRequest, "Tanggal pengajuan wajib diisi dengan benar")
			return
		}
		if errJumlah != nil || jumlah <= 0 {
			kirimError(http.StatusBadRequest, "Jumlah pinjaman harus lebih dari nol")
			return
		}
		if pb.KelipatanPinjaman > 0 && jumlah%pb.KelipatanPinjaman != 0 {
			kirimError(http.StatusBadRequest, fmt.Sprintf("Jumlah pinjaman harus kelipatan %s", rupiah(pb.KelipatanPinjaman)))
			return
		}
		if errTenor != nil || tenor < pb.TenorMin || tenor > pb.TenorMax {
			kirimError(http.StatusBadRequest, fmt.Sprintf("Tenor harus bilangan bulat antara %d sampai %d bulan (BR-10)", pb.TenorMin, pb.TenorMax))
			return
		}

		id, pesanBisnis, err := simpanPengajuanPinjaman(ctx, db, penggunaDariRequest(r), pb, anggotaID, jumlah, tenor, tujuan, tgl)
		if pesanBisnis != "" {
			kirimError(http.StatusConflict, pesanBisnis)
			return
		}
		if err != nil {
			handleError(w, err)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/pinjaman/%d", id), http.StatusSeeOther)
	}
}

func simpanPengajuanPinjaman(ctx context.Context, db *sql.DB, pelaku *Pengguna, pb ParameterBisnis, anggotaID int, jumlah int64, tenor int, tujuan string, tgl time.Time) (int, string, error) {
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
		return 0, "Hanya anggota berstatus AKTIF yang dapat mengajukan pinjaman (BR-07)", nil
	}

	info, err := hitungInfoBatasAnggota(ctx, tx, tx, anggotaID, pb.BatasPinjamanKali)
	if err != nil {
		return 0, "", err
	}
	if !info.PokokLengkap {
		return 0, "Anggota belum melunasi simpanan pokok sehingga tidak dapat mengajukan pinjaman (FR-B05)", nil
	}
	if info.PinjamanAktif != "" {
		return 0, fmt.Sprintf("Anggota masih memiliki pinjaman terbuka (%s) (BR-09)", info.PinjamanAktif), nil
	}
	if jumlah > info.BatasPinjaman {
		return 0, fmt.Sprintf("Jumlah pinjaman melebihi batas pinjaman %s (%dx simpanan pokok + wajib) (BR-08)", rupiah(info.BatasPinjaman), pb.BatasPinjamanKali), nil
	}

	res, err := tx.ExecContext(ctx, `INSERT INTO pinjaman
		(anggota_id, jumlah_pinjaman, tenor_bulan, tujuan, batas_pinjaman, tarif_jasa_persen, denda_per_hari, biaya_admin_persen, status, tanggal_pengajuan, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'DIAJUKAN', ?, ?)`,
		anggotaID, jumlah, tenor, tujuan, info.BatasPinjaman, pb.TarifJasaPersen, pb.DendaPerHari, pb.BiayaAdminPelunasanPct, iso(tgl), time.Now(),
	)
	if err != nil {
		return 0, "", err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, "", err
	}
	noPinjaman := fmt.Sprintf("PJM-%s-%04d", tgl.Format("200601"), id)
	if _, err := tx.ExecContext(ctx, "UPDATE pinjaman SET no_pinjaman = ? WHERE id = ?", noPinjaman, id); err != nil {
		return 0, "", err
	}

	if err := catatAudit(ctx, tx, pelaku, "TAMBAH", "pinjaman", int(id), nil, map[string]any{
		"no_pinjaman":        noPinjaman,
		"anggota_id":         anggotaID,
		"jumlah_pinjaman":    jumlah,
		"tenor_bulan":        tenor,
		"batas_pinjaman":     info.BatasPinjaman,
		"tarif_jasa_persen":  pb.TarifJasaPersen,
		"denda_per_hari":     pb.DendaPerHari,
		"biaya_admin_persen": pb.BiayaAdminPelunasanPct,
	}, tujuan); err != nil {
		return 0, "", err
	}
	if err := tx.Commit(); err != nil {
		return 0, "", err
	}
	return int(id), "", nil
}

// ===== Detail pinjaman =====

func ambilPembayaranPinjaman(ctx context.Context, db *sql.DB, pinjamanID int) ([]PembayaranRingkas, int, error) {
	rows, err := db.QueryContext(ctx, `SELECT b.id, COALESCE(b.no_bukti, ''), b.jenis, b.tanggal_bayar, b.jumlah_bayar, b.metode, b.keterangan, b.status, COALESCE(b.alasan_batal, ''),
		COALESCE((SELECT SUM(a.jumlah) FROM pembayaran_alokasi a WHERE a.pembayaran_id = b.id AND a.komponen = 'DENDA'), 0),
		COALESCE((SELECT SUM(a.jumlah) FROM pembayaran_alokasi a WHERE a.pembayaran_id = b.id AND a.komponen = 'JASA'), 0),
		COALESCE((SELECT SUM(a.jumlah) FROM pembayaran_alokasi a WHERE a.pembayaran_id = b.id AND a.komponen = 'POKOK'), 0),
		COALESCE((SELECT SUM(a.jumlah) FROM pembayaran_alokasi a WHERE a.pembayaran_id = b.id AND a.komponen = 'BIAYA_ADMIN'), 0)
		FROM pembayaran b WHERE b.pinjaman_id = ? ORDER BY b.tanggal_bayar DESC, b.id DESC`, pinjamanID)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var list []PembayaranRingkas
	idTerbaru := 0
	for rows.Next() {
		var p PembayaranRingkas
		if err := rows.Scan(&p.ID, &p.NoBukti, &p.Jenis, &p.Tanggal, &p.Jumlah, &p.Metode, &p.Keterangan, &p.Status, &p.AlasanBatal,
			&p.TotalDenda, &p.TotalJasa, &p.TotalPokok, &p.TotalAdmin); err != nil {
			return nil, 0, err
		}
		if idTerbaru == 0 && p.Status == "VALID" {
			idTerbaru = p.ID
		}
		list = append(list, p)
	}
	return list, idTerbaru, rows.Err()
}

func pinjamanDetailHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		tampilDetailPinjaman(w, r, db, id, "", http.StatusOK)
	}
}

func tampilDetailPinjaman(w http.ResponseWriter, r *http.Request, db *sql.DB, id int, pesan string, kode int) {
	ctx := r.Context()
	p, err := getPinjamanById(ctx, db, id)
	if err != nil {
		handleError(w, err)
		return
	}
	jadwal, err := ambilJadwalPinjaman(ctx, db, id)
	if err != nil {
		handleError(w, err)
		return
	}
	hariIniTgl := tanggalHariIniWIB()
	ringkasan := hitungRingkasanPinjaman(jadwal, hariIniTgl, p.DendaPerHari)

	riwayat, idTerbaru, err := ambilPembayaranPinjaman(ctx, db, id)
	if err != nil {
		handleError(w, err)
		return
	}

	var kuotasi *KuotasiPelunasan
	if p.Status == "AKTIF" {
		if q, err := hitungKuotasiPelunasan(jadwal, hariIniTgl, p.DendaPerHari, p.BiayaAdminPersen); err == nil {
			kuotasi = &q
		}
	}

	if kode != http.StatusOK {
		w.WriteHeader(kode)
	}
	render(w, r, tplPinjamanDetail, DetailPinjaman{
		Pinjaman:       p,
		Ringkasan:      ringkasan,
		Pembayaran:     riwayat,
		IDBayarTerbaru: idTerbaru,
		KuotasiInfo:    kuotasi,
		Pesan:          pesan,
	})
}

// ===== Persetujuan, Penolakan, Pembatalan Pinjaman (FR-D03, FR-D05) =====

func pinjamanSetujuHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		pesanBisnis, err := ubahStatusPinjaman(r.Context(), db, penggunaDariRequest(r), id, "DISETUJUI", "")
		if pesanBisnis != "" {
			tampilDetailPinjaman(w, r, db, id, pesanBisnis, http.StatusConflict)
			return
		}
		if err != nil {
			handleError(w, err)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/pinjaman/%d", id), http.StatusSeeOther)
	}
}

func pinjamanTolakHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		alasan := strings.TrimSpace(r.PostFormValue("alasan"))
		if alasan == "" {
			tampilDetailPinjaman(w, r, db, id, "Alasan penolakan wajib diisi (FR-D03)", http.StatusBadRequest)
			return
		}
		pesanBisnis, err := ubahStatusPinjaman(r.Context(), db, penggunaDariRequest(r), id, "DITOLAK", alasan)
		if pesanBisnis != "" {
			tampilDetailPinjaman(w, r, db, id, pesanBisnis, http.StatusConflict)
			return
		}
		if err != nil {
			handleError(w, err)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/pinjaman/%d", id), http.StatusSeeOther)
	}
}

func pinjamanBatalHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		alasan := strings.TrimSpace(r.PostFormValue("alasan"))
		if alasan == "" {
			tampilDetailPinjaman(w, r, db, id, "Alasan pembatalan wajib diisi (FR-D05)", http.StatusBadRequest)
			return
		}
		pesanBisnis, err := ubahStatusPinjaman(r.Context(), db, penggunaDariRequest(r), id, "DIBATALKAN", alasan)
		if pesanBisnis != "" {
			tampilDetailPinjaman(w, r, db, id, pesanBisnis, http.StatusConflict)
			return
		}
		if err != nil {
			handleError(w, err)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/pinjaman/%d", id), http.StatusSeeOther)
	}
}

func ubahStatusPinjaman(ctx context.Context, db *sql.DB, pelaku *Pengguna, id int, statusBaru, alasan string) (string, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	var statusLama string
	if err := tx.QueryRowContext(ctx, "SELECT status FROM pinjaman WHERE id = ? FOR UPDATE", id).Scan(&statusLama); err != nil {
		return "", err
	}

	switch statusBaru {
	case "DISETUJUI":
		if statusLama != "DIAJUKAN" {
			return "Hanya pinjaman berstatus DIAJUKAN yang dapat disetujui", nil
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE pinjaman SET status = 'DISETUJUI', disetujui_oleh = ?, tanggal_disetujui = ? WHERE id = ?",
			pelaku.ID, hariIni(), id,
		); err != nil {
			return "", err
		}
	case "DITOLAK":
		if statusLama != "DIAJUKAN" {
			return "Hanya pinjaman berstatus DIAJUKAN yang dapat ditolak", nil
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE pinjaman SET status = 'DITOLAK', alasan_status = ? WHERE id = ?",
			alasan, id,
		); err != nil {
			return "", err
		}
	case "DIBATALKAN":
		if statusLama != "DIAJUKAN" && statusLama != "DISETUJUI" {
			return "Hanya pengajuan atau persetujuan sebelum pencairan yang dapat dibatalkan", nil
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE pinjaman SET status = 'DIBATALKAN', alasan_status = ? WHERE id = ?",
			alasan, id,
		); err != nil {
			return "", err
		}
	}

	if err := catatAudit(ctx, tx, pelaku, statusBaru, "pinjaman", id, map[string]any{"status": statusLama}, map[string]any{"status": statusBaru, "alasan": alasan}, alasan); err != nil {
		return "", err
	}
	return "", tx.Commit()
}

// ===== Pencairan Pinjaman (FR-D04, FR-E01) =====

func buatFormCairkan(p Pinjaman, tgl time.Time, metode, referensi, pesan string) FormCairkan {
	jadwal := buatJadwalAngsuran(p.JumlahPinjaman, p.TenorBulan, p.TarifJasaPersen, tgl)
	var totalJasa int64
	for _, b := range jadwal {
		totalJasa += b.Jasa
	}
	return FormCairkan{
		Pinjaman:  p,
		Tanggal:   tgl,
		Metode:    metode,
		Referensi: referensi,
		Jadwal:    jadwal,
		TotalJasa: totalJasa,
		TotalAll:  p.JumlahPinjaman + totalJasa,
		Pesan:     pesan,
	}
}

func pinjamanCairkanFormHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		p, err := getPinjamanById(r.Context(), db, id)
		if err != nil {
			handleError(w, err)
			return
		}
		if p.Status != "DISETUJUI" {
			tampilDetailPinjaman(w, r, db, id, "Hanya pinjaman berstatus DISETUJUI yang dapat dicairkan", http.StatusConflict)
			return
		}
		tgl := tanggalHariIniWIB()
		if s := r.URL.Query().Get("tanggal_pencairan"); s != "" {
			if t, err := parseTanggal(s); err == nil {
				tgl = t
			}
		} else if s := r.URL.Query().Get("tanggal"); s != "" {
			if t, err := parseTanggal(s); err == nil {
				tgl = t
			}
		}
		render(w, r, tplPinjamanCairkan, buatFormCairkan(p, tgl, "Transfer", "", ""))
	}
}

func pinjamanCairkanProsesHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		p, err := getPinjamanById(r.Context(), db, id)
		if err != nil {
			handleError(w, err)
			return
		}

		tgl, errTgl := parseTanggal(r.PostFormValue("tanggal_pencairan"))
		metode := strings.TrimSpace(r.PostFormValue("metode_pencairan"))
		referensi := strings.TrimSpace(r.PostFormValue("referensi_pencairan"))

		if errTgl != nil || tgl.IsZero() {
			w.WriteHeader(http.StatusBadRequest)
			render(w, r, tplPinjamanCairkan, buatFormCairkan(p, tanggalHariIniWIB(), metode, referensi, "Tanggal pencairan wajib diisi dengan benar"))
			return
		}
		if normalTanggal(tgl).Before(normalTanggal(p.TanggalPengajuan)) {
			w.WriteHeader(http.StatusBadRequest)
			render(w, r, tplPinjamanCairkan, buatFormCairkan(p, tgl, metode, referensi, "Tanggal pencairan tidak boleh sebelum tanggal pengajuan"))
			return
		}
		if metode == "" {
			w.WriteHeader(http.StatusBadRequest)
			render(w, r, tplPinjamanCairkan, buatFormCairkan(p, tgl, metode, referensi, "Metode pencairan wajib dipilih"))
			return
		}

		pesanBisnis, err := cairkanPinjaman(r.Context(), db, penggunaDariRequest(r), id, tgl, metode, referensi)
		if pesanBisnis != "" {
			w.WriteHeader(http.StatusConflict)
			render(w, r, tplPinjamanCairkan, buatFormCairkan(p, tgl, metode, referensi, pesanBisnis))
			return
		}
		if err != nil {
			handleError(w, err)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/pinjaman/%d/bukti", id), http.StatusSeeOther)
	}
}

func cairkanPinjaman(ctx context.Context, db *sql.DB, pelaku *Pengguna, id int, tgl time.Time, metode, referensi string) (string, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	p, err := getPinjamanById(ctx, tx, id)
	if err != nil {
		return "", err
	}
	if p.Status != "DISETUJUI" {
		return "Hanya pinjaman berstatus DISETUJUI yang dapat dicairkan", nil
	}

	var statusAnggota string
	if err := tx.QueryRowContext(ctx, "SELECT status FROM anggota WHERE id = ? FOR UPDATE", p.AnggotaID).Scan(&statusAnggota); err != nil {
		return "", err
	}
	if statusAnggota != "AKTIF" {
		return "Validasi ulang gagal: anggota sudah berstatus KELUAR (BR-07, BR-11)", nil
	}

	// Validasi ulang BR-08 dan BR-09 saat pencairan (FR-D04, BR-11)
	pb, err := ambilParameterBisnis(ctx, tx)
	if err != nil {
		return "", err
	}
	pokok, wajib, _, err := ambilSaldoSimpananAnggota(ctx, tx, p.AnggotaID)
	if err != nil {
		return "", err
	}
	batasSaatIni := pb.BatasPinjamanKali * (pokok + wajib)
	if p.JumlahPinjaman > batasSaatIni {
		return fmt.Sprintf("Validasi ulang gagal: jumlah pinjaman (%s) melebihi batas saat ini (%s) (BR-08, BR-11)", rupiah(p.JumlahPinjaman), rupiah(batasSaatIni)), nil
	}

	var lainAktif int
	if err := tx.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM pinjaman WHERE anggota_id = ? AND id <> ? AND status IN ('DIAJUKAN', 'DISETUJUI', 'AKTIF')",
		p.AnggotaID, p.ID,
	).Scan(&lainAktif); err != nil {
		return "", err
	}
	if lainAktif > 0 {
		return "Validasi ulang gagal: anggota masih memiliki pinjaman lain yang aktif/terbuka (BR-09, BR-11)", nil
	}

	if _, err := tx.ExecContext(ctx, `UPDATE pinjaman
		SET status = 'AKTIF', tanggal_pencairan = ?, metode_pencairan = ?, referensi_pencairan = ?
		WHERE id = ?`, iso(tgl), metode, referensi, p.ID); err != nil {
		return "", err
	}

	jadwal := buatJadwalAngsuran(p.JumlahPinjaman, p.TenorBulan, p.TarifJasaPersen, tgl)
	for _, b := range jadwal {
		if _, err := tx.ExecContext(ctx, `INSERT INTO jadwal_angsuran
			(pinjaman_id, angsuran_ke, tanggal_jatuh_tempo, pokok, jasa, status)
			VALUES (?, ?, ?, ?, ?, 'BELUM_BAYAR')`,
			p.ID, b.AngsuranKe, iso(b.TanggalJatuhTempo), b.Pokok, b.Jasa,
		); err != nil {
			return "", err
		}
	}

	if err := catatAudit(ctx, tx, pelaku, "CAIRKAN", "pinjaman", p.ID,
		map[string]any{"status": "DISETUJUI"},
		map[string]any{"status": "AKTIF", "tanggal_pencairan": iso(tgl), "metode": metode, "referensi": referensi},
		referensi,
	); err != nil {
		return "", err
	}
	return "", tx.Commit()
}

// ===== Bukti pencairan pinjaman (FR-D08) =====

func pinjamanBuktiHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		p, err := getPinjamanById(r.Context(), db, id)
		if err != nil {
			handleError(w, err)
			return
		}
		if p.Status != "AKTIF" && p.Status != "LUNAS" {
			tampilDetailPinjaman(w, r, db, id, "Bukti pencairan hanya tersedia setelah pinjaman dicairkan", http.StatusBadRequest)
			return
		}
		jadwal, err := ambilJadwalPinjaman(r.Context(), db, id)
		if err != nil {
			handleError(w, err)
			return
		}
		ringkasan := hitungRingkasanPinjaman(jadwal, tanggalHariIniWIB(), p.DendaPerHari)
		render(w, r, tplPinjamanBukti, DetailPinjaman{
			Pinjaman:  p,
			Ringkasan: ringkasan,
		})
	}
}
