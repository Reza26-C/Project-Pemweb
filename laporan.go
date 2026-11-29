package main

import (
	"context"
	"database/sql"
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ===== Modul H: dashboard dan laporan (FR-H01 s.d. FR-H06, BR-34 s.d. BR-36) =====

type BatangBulanan struct {
	Bulan          string // YYYY-MM
	PendapatanJasa int64
	PendapatanDenda int64
	Total          int64
	BiayaAdmin     int64
	TinggiJasaPct  int
	TinggiDendaPct int
}

type JatuhTempoDekat struct {
	PinjamanID   int
	NoPinjaman   string
	AnggotaID    int
	NomorAnggota string
	NamaAnggota  string
	AngsuranKe   int
	JatuhTempo   time.Time
	Jumlah       int64
}

type HalamanDashboard struct {
	AnggotaAktif       int
	TotalAnggota       int
	TotalSimpanan      int64
	SisaPokokPinjaman  int64
	PinjamanAktifCount int
	JumlahMenunggak    int
	TotalTunggakan     int64
	Grafik6Bulan       []BatangBulanan
	JatuhTempo7Hari    []JatuhTempoDekat
}

type HalamanKartuPinjaman struct {
	Pinjaman    Pinjaman
	Ringkasan   RingkasanPinjaman
	Pembayaran  []PembayaranRingkas
	KuotasiInfo *KuotasiPelunasan
	TanggalCetak time.Time
}

type ItemTunggakan struct {
	PinjamanID      int
	NoPinjaman      string
	AnggotaID       int
	NomorAnggota    string
	NamaAnggota     string
	Departemen      string
	JumlahPinjaman  int64
	SisaPokok       int64
	JumlahMenunggak int
	HariTerlambat   int
	TunggakanPokok  int64
	TunggakanJasa   int64
	DendaBerjalan   int64
	TotalTunggakan  int64
}

type HalamanLaporanTunggakan struct {
	Tanggal         time.Time
	MinHari         int
	Departemen      string
	DaftarDept      []string
	Daftar          []ItemTunggakan
	TotalTunggakan  int64
	TotalDenda      int64
	TotalSisaPokok  int64
}

type RincianTransaksiPendapatan struct {
	Tanggal    time.Time
	NoBukti    string
	NoPinjaman string
	Nama       string
	Jenis      string
	Jasa       int64
	Denda      int64
	BiayaAdmin int64
	TotalBayar int64
}

type KelompokRincianBulan struct {
	Bulan     string
	Transaksi []RincianTransaksiPendapatan
}

type HalamanLaporanPendapatan struct {
	Dari            string // YYYY-MM
	Sampai          string // YYYY-MM
	Bulanan         []BatangBulanan
	TotalJasa       int64
	TotalDenda      int64
	TotalGabungan   int64
	TotalBiayaAdmin int64
	Rincian         []KelompokRincianBulan
}

type ItemRekapSimpanan struct {
	AnggotaID    int
	NomorAnggota string
	Nama         string
	Departemen   string
	Status       string
	Pokok        int64
	Wajib        int64
	Sukarela     int64
	Total        int64
}

type HalamanRekapSimpanan struct {
	Status        string
	Departemen    string
	DaftarDept    []string
	Daftar        []ItemRekapSimpanan
	TotalPokok    int64
	TotalWajib    int64
	TotalSukarela int64
	TotalSemua    int64
}

// ===== Helper CSV =====

func tulisCSV(w http.ResponseWriter, namaFile string, header []string, baris [][]string) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", namaFile))
	_, _ = w.Write([]byte("\xEF\xBB\xBF")) // UTF-8 BOM agar terbaca rapi di Excel
	cw := csv.NewWriter(w)
	_ = cw.Write(header)
	for _, b := range baris {
		_ = cw.Write(b)
	}
	cw.Flush()
}

func ambilDaftarDepartemen(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, "SELECT DISTINCT departemen FROM anggota ORDER BY departemen")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		list = append(list, d)
	}
	return list, rows.Err()
}

// hitungDataTunggakan mengevaluasi seluruh pinjaman AKTIF pada tglAcuan menggunakan fungsi murni hitung.go.
func hitungDataTunggakan(ctx context.Context, db *sql.DB, tglAcuan time.Time, minHari int, departemen string) ([]ItemTunggakan, error) {
	where := "WHERE p.status = 'AKTIF'"
	var args []any
	if departemen != "" {
		where += " AND a.departemen = ?"
		args = append(args, departemen)
	}

	rows, err := db.QueryContext(ctx, `SELECT p.id, COALESCE(p.no_pinjaman, ''), p.anggota_id, COALESCE(a.nomor_anggota, ''),
		a.nama, a.departemen, p.jumlah_pinjaman, p.denda_per_hari
		FROM pinjaman p JOIN anggota a ON a.id = p.anggota_id `+where+` ORDER BY a.nomor_anggota, p.id`, args...)
	if err != nil {
		return nil, err
	}
	type rowPinjaman struct {
		id         int
		no         string
		anggotaID  int
		nomor      string
		nama       string
		departemen string
		jumlah     int64
		denda      int64
	}
	var pinjamanList []rowPinjaman
	for rows.Next() {
		var x rowPinjaman
		if err := rows.Scan(&x.id, &x.no, &x.anggotaID, &x.nomor, &x.nama, &x.departemen, &x.jumlah, &x.denda); err != nil {
			rows.Close()
			return nil, err
		}
		pinjamanList = append(pinjamanList, x)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	var hasil []ItemTunggakan
	for _, p := range pinjamanList {
		jadwal, err := ambilJadwalPinjaman(ctx, db, p.id)
		if err != nil {
			return nil, err
		}
		r := hitungRingkasanPinjaman(jadwal, tglAcuan, p.denda)
		if r.JumlahMenunggak == 0 || r.HariTerlambatMaks < minHari {
			continue
		}
		hasil = append(hasil, ItemTunggakan{
			PinjamanID:      p.id,
			NoPinjaman:      p.no,
			AnggotaID:       p.anggotaID,
			NomorAnggota:    p.nomor,
			NamaAnggota:     p.nama,
			Departemen:      p.departemen,
			JumlahPinjaman:  p.jumlah,
			SisaPokok:       r.SisaPokok,
			JumlahMenunggak: r.JumlahMenunggak,
			HariTerlambat:   r.HariTerlambatMaks,
			TunggakanPokok:  r.TunggakanPokok,
			TunggakanJasa:   r.TunggakanJasa,
			DendaBerjalan:   r.DendaBerjalan,
			TotalTunggakan:  r.TotalTunggakan,
		})
	}
	return hasil, nil
}

// ambilPendapatanBulanan mengumpulkan pendapatan jasa, denda, dan biaya admin (dasar kas, BR-36).
func ambilPendapatanBulanan(ctx context.Context, db *sql.DB, dariYM, sampaiYM string) ([]BatangBulanan, error) {
	tDari, err := time.ParseInLocation("2006-01", dariYM, wib)
	if err != nil {
		return nil, err
	}
	tSampai, err := time.ParseInLocation("2006-01", sampaiYM, wib)
	if err != nil {
		return nil, err
	}
	if tSampai.Before(tDari) {
		tSampai = tDari
	}

	tglAwal := tDari.Format("2006-01-02")
	tglAkhir := tSampai.AddDate(0, 1, -1).Format("2006-01-02")

	rows, err := db.QueryContext(ctx, `SELECT DATE_FORMAT(b.tanggal_bayar, '%Y-%m') AS ym,
		COALESCE(SUM(CASE WHEN a.komponen = 'JASA' THEN a.jumlah ELSE 0 END), 0) AS jasa,
		COALESCE(SUM(CASE WHEN a.komponen = 'DENDA' THEN a.jumlah ELSE 0 END), 0) AS denda,
		COALESCE(SUM(CASE WHEN a.komponen = 'BIAYA_ADMIN' THEN a.jumlah ELSE 0 END), 0) AS admin
		FROM pembayaran b
		JOIN pembayaran_alokasi a ON a.pembayaran_id = b.id
		WHERE b.status = 'VALID' AND b.tanggal_bayar BETWEEN ? AND ?
		GROUP BY ym ORDER BY ym`, tglAwal, tglAkhir)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	peta := map[string]BatangBulanan{}
	for rows.Next() {
		var b BatangBulanan
		if err := rows.Scan(&b.Bulan, &b.PendapatanJasa, &b.PendapatanDenda, &b.BiayaAdmin); err != nil {
			return nil, err
		}
		b.Total = b.PendapatanJasa + b.PendapatanDenda
		peta[b.Bulan] = b
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var daftar []BatangBulanan
	var maks int64
	for cur := tDari; !cur.After(tSampai); cur = cur.AddDate(0, 1, 0) {
		ym := cur.Format("2006-01")
		b, ada := peta[ym]
		if !ada {
			b = BatangBulanan{Bulan: ym}
		}
		if b.PendapatanJasa > maks {
			maks = b.PendapatanJasa
		}
		if b.PendapatanDenda > maks {
			maks = b.PendapatanDenda
		}
		daftar = append(daftar, b)
	}
	for i := range daftar {
		if maks > 0 {
			daftar[i].TinggiJasaPct = hitungPersenTinggi(daftar[i].PendapatanJasa, maks)
			daftar[i].TinggiDendaPct = hitungPersenTinggi(daftar[i].PendapatanDenda, maks)
		}
	}
	return daftar, nil
}

func hitungPersenTinggi(nilai, maks int64) int {
	if nilai <= 0 || maks <= 0 {
		return 0
	}
	p := int((nilai * 100) / maks)
	if p < 4 {
		return 4
	}
	return p
}

// ===== Dashboard (FR-H05) =====

func dashboardHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		var d HalamanDashboard

		if err := db.QueryRowContext(ctx, "SELECT COUNT(*), COALESCE(SUM(CASE WHEN status = 'AKTIF' THEN 1 ELSE 0 END), 0) FROM anggota").
			Scan(&d.TotalAnggota, &d.AnggotaAktif); err != nil {
			handleError(w, err)
			return
		}

		if err := db.QueryRowContext(ctx, "SELECT COALESCE(SUM(CASE arah WHEN 'SETOR' THEN jumlah ELSE -jumlah END), 0) FROM simpanan WHERE status = 'VALID'").
			Scan(&d.TotalSimpanan); err != nil {
			handleError(w, err)
			return
		}

		if err := db.QueryRowContext(ctx, `SELECT COUNT(*),
			COALESCE((SELECT SUM(g.pokok - g.pokok_terbayar) FROM jadwal_angsuran g JOIN pinjaman p2 ON p2.id = g.pinjaman_id WHERE p2.status = 'AKTIF'), 0)
			FROM pinjaman WHERE status = 'AKTIF'`).
			Scan(&d.PinjamanAktifCount, &d.SisaPokokPinjaman); err != nil {
			handleError(w, err)
			return
		}

		sekarang := tanggalHariIniWIB()
		tunggakan, err := hitungDataTunggakan(ctx, db, sekarang, 0, "")
		if err != nil {
			handleError(w, err)
			return
		}
		d.JumlahMenunggak = len(tunggakan)
		for _, t := range tunggakan {
			d.TotalTunggakan += t.TotalTunggakan
		}

		bulanIni := time.Date(sekarang.Year(), sekarang.Month(), 1, 0, 0, 0, 0, wib)
		dari6 := bulanIni.AddDate(0, -5, 0).Format("2006-01")
		sampai6 := bulanIni.Format("2006-01")
		d.Grafik6Bulan, err = ambilPendapatanBulanan(ctx, db, dari6, sampai6)
		if err != nil {
			handleError(w, err)
			return
		}

		batas7 := sekarang.AddDate(0, 0, 7)
		rows, err := db.QueryContext(ctx, `SELECT p.id, COALESCE(p.no_pinjaman, ''), a.id, COALESCE(a.nomor_anggota, ''), a.nama,
			g.angsuran_ke, g.tanggal_jatuh_tempo,
			((g.pokok - g.pokok_terbayar) + (g.jasa - g.jasa_terbayar - g.jasa_dibebaskan)) AS sisa
			FROM jadwal_angsuran g
			JOIN pinjaman p ON p.id = g.pinjaman_id
			JOIN anggota a ON a.id = p.anggota_id
			WHERE p.status = 'AKTIF' AND g.status IN ('BELUM_BAYAR', 'SEBAGIAN')
			AND g.tanggal_jatuh_tempo BETWEEN ? AND ?
			ORDER BY g.tanggal_jatuh_tempo ASC, a.nama ASC LIMIT 10`, iso(sekarang), iso(batas7))
		if err != nil {
			handleError(w, err)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var jt JatuhTempoDekat
			if err := rows.Scan(&jt.PinjamanID, &jt.NoPinjaman, &jt.AnggotaID, &jt.NomorAnggota, &jt.NamaAnggota,
				&jt.AngsuranKe, &jt.JatuhTempo, &jt.Jumlah); err != nil {
				handleError(w, err)
				return
			}
			d.JatuhTempo7Hari = append(d.JatuhTempo7Hari, jt)
		}
		if err := rows.Err(); err != nil {
			handleError(w, err)
			return
		}

		render(w, r, tplHome, d)
	}
}

// ===== Kartu Pinjaman (FR-H01, BR-34) =====

func kartuPinjamanHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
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

		riwayat, _, err := ambilPembayaranPinjaman(ctx, db, id)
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

		if r.URL.Query().Get("ekspor") == "csv" {
			var baris [][]string
			for _, d := range ringkasan.Detail {
				baris = append(baris, []string{
					strconv.Itoa(d.Baris.AngsuranKe),
					tanggal(d.Baris.TanggalJatuhTempo),
					strconv.FormatInt(d.Baris.Pokok, 10),
					strconv.FormatInt(d.Baris.Jasa, 10),
					strconv.FormatInt(d.Baris.PokokTerbayar, 10),
					strconv.FormatInt(d.Baris.JasaTerbayar, 10),
					strconv.FormatInt(d.Baris.DendaTerbayar, 10),
					strconv.FormatInt(d.SisaPokok, 10),
					strconv.FormatInt(d.SisaJasa, 10),
					strconv.Itoa(d.HariTerlambat),
					strconv.FormatInt(d.DendaTerutang, 10),
					d.Baris.Status,
				})
			}
			tulisCSV(w, fmt.Sprintf("kartu-pinjaman-%s.csv", p.NoPinjaman),
				[]string{"Ke", "Jatuh Tempo", "Pokok", "Jasa", "Pokok Terbayar", "Jasa Terbayar", "Denda Terbayar", "Sisa Pokok", "Sisa Jasa", "Hari Terlambat", "Denda Berjalan", "Status"},
				baris)
			return
		}

		render(w, r, tplLaporanKartu, HalamanKartuPinjaman{
			Pinjaman:     p,
			Ringkasan:    ringkasan,
			Pembayaran:   riwayat,
			KuotasiInfo:  kuotasi,
			TanggalCetak: hariIniTgl,
		})
	}
}

// ===== Daftar Anggota Menunggak (FR-H02, BR-35) =====

func laporanTunggakanHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		q := r.URL.Query()
		tgl := tanggalHariIniWIB()
		if s := q.Get("tanggal"); s != "" {
			if t, err := parseTanggal(s); err == nil {
				tgl = t
			}
		}
		minHari, _ := strconv.Atoi(q.Get("min_hari"))
		if minHari < 0 {
			minHari = 0
		}
		dept := strings.TrimSpace(q.Get("departemen"))

		daftar, err := hitungDataTunggakan(ctx, db, tgl, minHari, dept)
		if err != nil {
			handleError(w, err)
			return
		}
		depts, err := ambilDaftarDepartemen(ctx, db)
		if err != nil {
			handleError(w, err)
			return
		}

		var totalTunggakan, totalDenda, totalSisaPokok int64
		for _, item := range daftar {
			totalTunggakan += item.TotalTunggakan
			totalDenda += item.DendaBerjalan
			totalSisaPokok += item.SisaPokok
		}

		if q.Get("ekspor") == "csv" {
			var baris [][]string
			for _, x := range daftar {
				baris = append(baris, []string{
					x.NoPinjaman, x.NomorAnggota, x.NamaAnggota, x.Departemen,
					strconv.Itoa(x.JumlahMenunggak), strconv.Itoa(x.HariTerlambat),
					strconv.FormatInt(x.TunggakanPokok, 10), strconv.FormatInt(x.TunggakanJasa, 10),
					strconv.FormatInt(x.DendaBerjalan, 10), strconv.FormatInt(x.TotalTunggakan, 10),
					strconv.FormatInt(x.SisaPokok, 10),
				})
			}
			tulisCSV(w, fmt.Sprintf("laporan-tunggakan-%s.csv", iso(tgl)),
				[]string{"No. Pinjaman", "No. Anggota", "Nama", "Departemen", "Angs. Menunggak", "Hari Terlambat Maks", "Tunggakan Pokok", "Tunggakan Jasa", "Denda Berjalan", "Total Tunggakan", "Sisa Pokok Pinjaman"},
				baris)
			return
		}

		render(w, r, tplLaporanTunggakan, HalamanLaporanTunggakan{
			Tanggal:        tgl,
			MinHari:        minHari,
			Departemen:     dept,
			DaftarDept:     depts,
			Daftar:         daftar,
			TotalTunggakan: totalTunggakan,
			TotalDenda:     totalDenda,
			TotalSisaPokok: totalSisaPokok,
		})
	}
}

// ===== Laporan Pendapatan Jasa dan Denda (FR-H03, BR-36) =====

func laporanPendapatanHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		q := r.URL.Query()
		sekarang := tanggalHariIniWIB()
		bulanIni := time.Date(sekarang.Year(), sekarang.Month(), 1, 0, 0, 0, 0, wib)

		dari := strings.TrimSpace(q.Get("dari"))
		sampai := strings.TrimSpace(q.Get("sampai"))
		if _, err := time.Parse("2006-01", dari); err != nil {
			dari = bulanIni.AddDate(0, -5, 0).Format("2006-01")
		}
		if _, err := time.Parse("2006-01", sampai); err != nil {
			sampai = bulanIni.Format("2006-01")
		}

		bulanan, err := ambilPendapatanBulanan(ctx, db, dari, sampai)
		if err != nil {
			handleError(w, err)
			return
		}

		var totalJasa, totalDenda, totalGabungan, totalAdmin int64
		for _, b := range bulanan {
			totalJasa += b.PendapatanJasa
			totalDenda += b.PendapatanDenda
			totalGabungan += b.Total
			totalAdmin += b.BiayaAdmin
		}

		if q.Get("ekspor") == "csv" {
			var baris [][]string
			for _, b := range bulanan {
				baris = append(baris, []string{
					bulanIndo(b.Bulan),
					strconv.FormatInt(b.PendapatanJasa, 10),
					strconv.FormatInt(b.PendapatanDenda, 10),
					strconv.FormatInt(b.Total, 10),
					strconv.FormatInt(b.BiayaAdmin, 10),
				})
			}
			tulisCSV(w, fmt.Sprintf("laporan-pendapatan-%s-%s.csv", dari, sampai),
				[]string{"Bulan", "Pendapatan Jasa", "Pendapatan Denda", "Total Jasa & Denda", "Biaya Adm. Pelunasan (Terpisah)"},
				baris)
			return
		}

		tDari, _ := time.ParseInLocation("2006-01", dari, wib)
		tSampai, _ := time.ParseInLocation("2006-01", sampai, wib)
		if tSampai.Before(tDari) {
			tSampai = tDari
		}
		tglAwal := tDari.Format("2006-01-02")
		tglAkhir := tSampai.AddDate(0, 1, -1).Format("2006-01-02")

		rows, err := db.QueryContext(ctx, `SELECT DATE_FORMAT(b.tanggal_bayar, '%Y-%m') AS ym,
			b.tanggal_bayar, COALESCE(b.no_bukti, ''), COALESCE(p.no_pinjaman, ''), ang.nama, b.jenis,
			COALESCE(SUM(CASE WHEN a.komponen = 'JASA' THEN a.jumlah ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN a.komponen = 'DENDA' THEN a.jumlah ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN a.komponen = 'BIAYA_ADMIN' THEN a.jumlah ELSE 0 END), 0),
			b.jumlah_bayar
			FROM pembayaran b
			JOIN pinjaman p ON p.id = b.pinjaman_id
			JOIN anggota ang ON ang.id = p.anggota_id
			LEFT JOIN pembayaran_alokasi a ON a.pembayaran_id = b.id
			WHERE b.status = 'VALID' AND b.tanggal_bayar BETWEEN ? AND ?
			GROUP BY b.id, ym, b.tanggal_bayar, b.no_bukti, p.no_pinjaman, ang.nama, b.jenis, b.jumlah_bayar
			ORDER BY b.tanggal_bayar ASC, b.id ASC`, tglAwal, tglAkhir)
		if err != nil {
			handleError(w, err)
			return
		}
		defer rows.Close()

		var rincian []KelompokRincianBulan
		indeks := map[string]int{}
		for rows.Next() {
			var ym string
			var t RincianTransaksiPendapatan
			if err := rows.Scan(&ym, &t.Tanggal, &t.NoBukti, &t.NoPinjaman, &t.Nama, &t.Jenis, &t.Jasa, &t.Denda, &t.BiayaAdmin, &t.TotalBayar); err != nil {
				handleError(w, err)
				return
			}
			pos, ada := indeks[ym]
			if !ada {
				pos = len(rincian)
				indeks[ym] = pos
				rincian = append(rincian, KelompokRincianBulan{Bulan: ym})
			}
			rincian[pos].Transaksi = append(rincian[pos].Transaksi, t)
		}
		if err := rows.Err(); err != nil {
			handleError(w, err)
			return
		}

		render(w, r, tplLaporanPendapatan, HalamanLaporanPendapatan{
			Dari:            dari,
			Sampai:          sampai,
			Bulanan:         bulanan,
			TotalJasa:       totalJasa,
			TotalDenda:      totalDenda,
			TotalGabungan:   totalGabungan,
			TotalBiayaAdmin: totalAdmin,
			Rincian:         rincian,
		})
	}
}

// ===== Rekap Saldo Simpanan Seluruh Anggota (FR-H06) =====

func laporanSimpananHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		q := r.URL.Query()
		status := q.Get("status")
		dept := strings.TrimSpace(q.Get("departemen"))

		where := "WHERE 1 = 1"
		var args []any
		if status == "AKTIF" || status == "KELUAR" {
			where += " AND a.status = ?"
			args = append(args, status)
		}
		if dept != "" {
			where += " AND a.departemen = ?"
			args = append(args, dept)
		}

		rows, err := db.QueryContext(ctx, `SELECT a.id, COALESCE(a.nomor_anggota, ''), a.nama, a.departemen, a.status,
			COALESCE(SUM(CASE WHEN s.status = 'VALID' AND s.jenis = 'POKOK' THEN (CASE s.arah WHEN 'SETOR' THEN s.jumlah ELSE -s.jumlah END) ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN s.status = 'VALID' AND s.jenis = 'WAJIB' THEN (CASE s.arah WHEN 'SETOR' THEN s.jumlah ELSE -s.jumlah END) ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN s.status = 'VALID' AND s.jenis = 'SUKARELA' THEN (CASE s.arah WHEN 'SETOR' THEN s.jumlah ELSE -s.jumlah END) ELSE 0 END), 0)
			FROM anggota a
			LEFT JOIN simpanan s ON s.anggota_id = a.id
			`+where+`
			GROUP BY a.id, a.nomor_anggota, a.nama, a.departemen, a.status
			ORDER BY a.nomor_anggota ASC, a.id ASC`, args...)
		if err != nil {
			handleError(w, err)
			return
		}
		defer rows.Close()

		var daftar []ItemRekapSimpanan
		var tPokok, tWajib, tSukarela, tSemua int64
		for rows.Next() {
			var it ItemRekapSimpanan
			if err := rows.Scan(&it.AnggotaID, &it.NomorAnggota, &it.Nama, &it.Departemen, &it.Status, &it.Pokok, &it.Wajib, &it.Sukarela); err != nil {
				handleError(w, err)
				return
			}
			it.Total = it.Pokok + it.Wajib + it.Sukarela
			tPokok += it.Pokok
			tWajib += it.Wajib
			tSukarela += it.Sukarela
			tSemua += it.Total
			daftar = append(daftar, it)
		}
		if err := rows.Err(); err != nil {
			handleError(w, err)
			return
		}

		if q.Get("ekspor") == "csv" {
			var baris [][]string
			for _, x := range daftar {
				baris = append(baris, []string{
					x.NomorAnggota, x.Nama, x.Departemen, x.Status,
					strconv.FormatInt(x.Pokok, 10), strconv.FormatInt(x.Wajib, 10),
					strconv.FormatInt(x.Sukarela, 10), strconv.FormatInt(x.Total, 10),
				})
			}
			tulisCSV(w, fmt.Sprintf("rekap-simpanan-%s.csv", hariIni()),
				[]string{"No. Anggota", "Nama", "Departemen", "Status", "Simpanan Pokok", "Simpanan Wajib", "Simpanan Sukarela", "Total Simpanan"},
				baris)
			return
		}

		depts, err := ambilDaftarDepartemen(ctx, db)
		if err != nil {
			handleError(w, err)
			return
		}

		render(w, r, tplLaporanSimpanan, HalamanRekapSimpanan{
			Status:        status,
			Departemen:    dept,
			DaftarDept:    depts,
			Daftar:        daftar,
			TotalPokok:    tPokok,
			TotalWajib:    tWajib,
			TotalSukarela: tSukarela,
			TotalSemua:    tSemua,
		})
	}
}
