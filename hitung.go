package main

import (
	"errors"
	"math"
	"time"
)

// ===== Fungsi murni perhitungan pinjaman, jadwal, denda, alokasi, dan pelunasan (BR-13 s.d. BR-37) =====

type BarisJadwal struct {
	ID                int
	PinjamanID        int
	AngsuranKe        int
	TanggalJatuhTempo time.Time
	Pokok             int64
	Jasa              int64
	PokokTerbayar     int64
	JasaTerbayar      int64
	DendaTerbayar     int64
	JasaDibebaskan    int64
	TanggalLunas      time.Time
	Status            string // BELUM_BAYAR, SEBAGIAN, LUNAS, LUNAS_DIPERCEPAT
}

func (b BarisJadwal) SisaPokok() int64 {
	s := b.Pokok - b.PokokTerbayar
	if s < 0 {
		return 0
	}
	return s
}

func (b BarisJadwal) SisaJasa() int64 {
	s := b.Jasa - b.JasaTerbayar - b.JasaDibebaskan
	if s < 0 {
		return 0
	}
	return s
}

func (b BarisJadwal) SudahLunas() bool {
	return b.Status == "LUNAS" || b.Status == "LUNAS_DIPERCEPAT"
}

type ItemAlokasi struct {
	JadwalID      int    // 0 untuk BIAYA_ADMIN
	AngsuranKe    int    // 0 untuk BIAYA_ADMIN
	Komponen      string // DENDA, JASA, POKOK, BIAYA_ADMIN
	Jumlah        int64
	HariTerlambat int
}

type HasilAlokasi struct {
	Alokasi       []ItemAlokasi
	JadwalBaru    []BarisJadwal
	TotalDenda    int64
	TotalJasa     int64
	TotalPokok    int64
	PinjamanLunas bool
}

type KuotasiPelunasan struct {
	Tanggal           time.Time
	SisaPokok         int64
	JasaBulanBerjalan int64
	BiayaAdmin        int64
	TunggakanJasa     int64
	DendaTerutang     int64
	JasaDibebaskan    int64
	TotalPelunasan    int64
	Alokasi           []ItemAlokasi
	JadwalBaru        []BarisJadwal
}

type DetailTagihanBaris struct {
	Baris           BarisJadwal
	HariTerlambat   int
	DendaAkumulasi  int64
	DendaTerutang   int64
	SisaJasa        int64
	SisaPokok       int64
	SisaTotal       int64
	SudahJatuhTempo bool
}

type RingkasanPinjaman struct {
	SisaPokok         int64
	SisaJasa          int64
	SisaPinjaman      int64 // sisa pokok + sisa jasa menurut jadwal (BR-34)
	DendaBerjalan     int64
	TunggakanPokok    int64
	TunggakanJasa     int64
	TotalTunggakan    int64 // tunggakan pokok + tunggakan jasa + denda berjalan
	TotalKewajiban    int64 // sisa pokok + sisa jasa + denda berjalan
	AngsuranLunas     int
	JumlahMenunggak   int
	HariTerlambatMaks int
	Detail            []DetailTagihanBaris
}

// normalTanggal menormalkan tanggal ke 00:00:00 WIB dengan mempertahankan tahun/bulan/hari kalender.
func normalTanggal(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, wib)
}

// buatJadwalAngsuran menyusun jadwal angsuran flat saat pencairan (BR-13 s.d. BR-15).
func buatJadwalAngsuran(jumlahPinjaman int64, tenor int, tarifJasaPersen float64, tglPencairan time.Time) []BarisJadwal {
	if tenor <= 0 || jumlahPinjaman <= 0 {
		return nil
	}
	jasaPerBulan := int64(math.Round(float64(jumlahPinjaman) * tarifJasaPersen / 100.0))
	pokokPerBulan := jumlahPinjaman / int64(tenor)
	selisihPembulatan := jumlahPinjaman - (pokokPerBulan * int64(tenor))

	tgl := normalTanggal(tglPencairan)
	tahun, bulan, _ := tgl.Date()

	jadwal := make([]BarisJadwal, 0, tenor)
	for i := 1; i <= tenor; i++ {
		pokok := pokokPerBulan
		if i == tenor {
			pokok += selisihPembulatan
		}
		jatuhTempo := time.Date(tahun, bulan+time.Month(i), 10, 0, 0, 0, 0, wib)
		jadwal = append(jadwal, BarisJadwal{
			AngsuranKe:        i,
			TanggalJatuhTempo: jatuhTempo,
			Pokok:             pokok,
			Jasa:              jasaPerBulan,
			Status:            "BELUM_BAYAR",
		})
	}
	return jadwal
}

// hitungHariTerlambat menghitung selisih hari setelah tanggal jatuh tempo (BR-17).
func hitungHariTerlambat(jatuhTempo, tglAcuan time.Time) int {
	jt := normalTanggal(jatuhTempo)
	acuan := normalTanggal(tglAcuan)
	if !acuan.After(jt) {
		return 0
	}
	return int(acuan.Sub(jt) / (24 * time.Hour))
}

// hitungDendaTerutang menghitung hari terlambat, akumulasi denda, dan sisa denda terutang (BR-17 s.d. BR-21).
func hitungDendaTerutang(j BarisJadwal, tglAcuan time.Time, dendaPerHari int64) (hari int, dendaAkumulasi, dendaTerutang int64) {
	if j.SudahLunas() || (j.SisaPokok() == 0 && j.SisaJasa() == 0) {
		return 0, 0, 0
	}
	hari = hitungHariTerlambat(j.TanggalJatuhTempo, tglAcuan)
	if hari <= 0 || dendaPerHari <= 0 {
		return hari, 0, 0
	}
	dendaAkumulasi = int64(hari) * dendaPerHari
	dendaTerutang = dendaAkumulasi - j.DendaTerbayar
	if dendaTerutang < 0 {
		dendaTerutang = 0
	}
	return hari, dendaAkumulasi, dendaTerutang
}

// hitungRingkasanPinjaman menghitung ringkasan status angsuran per tanggal acuan secara dinamis (FR-E06, BR-34, BR-35).
func hitungRingkasanPinjaman(jadwal []BarisJadwal, tglAcuan time.Time, dendaPerHari int64) RingkasanPinjaman {
	var r RingkasanPinjaman
	acuan := normalTanggal(tglAcuan)

	for _, b := range jadwal {
		sisaPokok := b.SisaPokok()
		sisaJasa := b.SisaJasa()
		hari, dendaAkum, dendaTerutang := hitungDendaTerutang(b, acuan, dendaPerHari)
		sudahJt := acuan.After(normalTanggal(b.TanggalJatuhTempo))

		if b.SudahLunas() {
			r.AngsuranLunas++
		} else {
			r.SisaPokok += sisaPokok
			r.SisaJasa += sisaJasa
			r.DendaBerjalan += dendaTerutang
			if sudahJt {
				r.JumlahMenunggak++
				r.TunggakanPokok += sisaPokok
				r.TunggakanJasa += sisaJasa
				if hari > r.HariTerlambatMaks {
					r.HariTerlambatMaks = hari
				}
			}
		}

		r.Detail = append(r.Detail, DetailTagihanBaris{
			Baris:           b,
			HariTerlambat:   hari,
			DendaAkumulasi:  dendaAkum,
			DendaTerutang:   dendaTerutang,
			SisaJasa:        sisaJasa,
			SisaPokok:       sisaPokok,
			SisaTotal:       dendaTerutang + sisaJasa + sisaPokok,
			SudahJatuhTempo: sudahJt,
		})
	}

	r.SisaPinjaman = r.SisaPokok + r.SisaJasa
	r.TotalTunggakan = r.TunggakanPokok + r.TunggakanJasa + r.DendaBerjalan
	r.TotalKewajiban = r.SisaPokok + r.SisaJasa + r.DendaBerjalan
	return r
}

// hitungAlokasiPembayaran mengalokasikan pembayaran ke angsuran terlama: denda -> jasa -> pokok (BR-22 s.d. BR-26).
func hitungAlokasiPembayaran(jadwal []BarisJadwal, tglBayar time.Time, dendaPerHari int64, jumlahBayar int64) (HasilAlokasi, error) {
	var hasil HasilAlokasi
	if jumlahBayar <= 0 {
		return hasil, errors.New("Jumlah pembayaran harus lebih dari nol")
	}

	ringkasan := hitungRingkasanPinjaman(jadwal, tglBayar, dendaPerHari)
	if ringkasan.TotalKewajiban == 0 {
		return hasil, errors.New("Pinjaman sudah tidak memiliki sisa kewajiban")
	}
	if jumlahBayar > ringkasan.TotalKewajiban {
		return hasil, errors.New("Jumlah pembayaran melebihi total sisa kewajiban; gunakan pelunasan dipercepat bila ingin melunasi sekaligus")
	}

	salinan := make([]BarisJadwal, len(jadwal))
	copy(salinan, jadwal)

	tgl := normalTanggal(tglBayar)
	sisa := jumlahBayar

	for i := range salinan {
		if sisa == 0 {
			break
		}
		if salinan[i].SudahLunas() {
			continue
		}

		hari, _, dendaTerutang := hitungDendaTerutang(salinan[i], tgl, dendaPerHari)

		if dendaTerutang > 0 && sisa > 0 {
			bayar := minInt64(sisa, dendaTerutang)
			hasil.Alokasi = append(hasil.Alokasi, ItemAlokasi{
				JadwalID:      salinan[i].ID,
				AngsuranKe:    salinan[i].AngsuranKe,
				Komponen:      "DENDA",
				Jumlah:        bayar,
				HariTerlambat: hari,
			})
			salinan[i].DendaTerbayar += bayar
			hasil.TotalDenda += bayar
			sisa -= bayar
		}

		sisaJasa := salinan[i].SisaJasa()
		if sisaJasa > 0 && sisa > 0 {
			bayar := minInt64(sisa, sisaJasa)
			hasil.Alokasi = append(hasil.Alokasi, ItemAlokasi{
				JadwalID:      salinan[i].ID,
				AngsuranKe:    salinan[i].AngsuranKe,
				Komponen:      "JASA",
				Jumlah:        bayar,
				HariTerlambat: hari,
			})
			salinan[i].JasaTerbayar += bayar
			hasil.TotalJasa += bayar
			sisa -= bayar
		}

		sisaPokok := salinan[i].SisaPokok()
		if sisaPokok > 0 && sisa > 0 {
			bayar := minInt64(sisa, sisaPokok)
			hasil.Alokasi = append(hasil.Alokasi, ItemAlokasi{
				JadwalID:      salinan[i].ID,
				AngsuranKe:    salinan[i].AngsuranKe,
				Komponen:      "POKOK",
				Jumlah:        bayar,
				HariTerlambat: hari,
			})
			salinan[i].PokokTerbayar += bayar
			hasil.TotalPokok += bayar
			sisa -= bayar
		}

		if salinan[i].SisaPokok() == 0 && salinan[i].SisaJasa() == 0 {
			salinan[i].Status = "LUNAS"
			salinan[i].TanggalLunas = tgl
		} else if salinan[i].PokokTerbayar > 0 || salinan[i].JasaTerbayar > 0 || salinan[i].DendaTerbayar > 0 {
			salinan[i].Status = "SEBAGIAN"
		}
	}

	lunasSemua := len(salinan) > 0
	for _, b := range salinan {
		if !b.SudahLunas() {
			lunasSemua = false
			break
		}
	}
	hasil.JadwalBaru = salinan
	hasil.PinjamanLunas = lunasSemua
	return hasil, nil
}

// hitungKuotasiPelunasan menghitung komponen pelunasan dipercepat per tanggal acuan (BR-28 s.d. BR-33).
func hitungKuotasiPelunasan(jadwal []BarisJadwal, tglPelunasan time.Time, dendaPerHari int64, biayaAdminPersen float64) (KuotasiPelunasan, error) {
	tgl := normalTanggal(tglPelunasan)
	q := KuotasiPelunasan{Tanggal: tgl}

	adaBelumJatuhTempo := false
	for _, b := range jadwal {
		if !b.SudahLunas() && normalTanggal(b.TanggalJatuhTempo).After(tgl) {
			adaBelumJatuhTempo = true
			break
		}
	}
	if !adaBelumJatuhTempo {
		return q, errors.New("Tidak ada angsuran yang belum jatuh tempo; gunakan pembayaran angsuran biasa")
	}

	salinan := make([]BarisJadwal, len(jadwal))
	copy(salinan, jadwal)

	sudahJasaBerjalan := false
	for i := range salinan {
		if salinan[i].SudahLunas() {
			continue
		}

		jt := normalTanggal(salinan[i].TanggalJatuhTempo)
		sisaPokok := salinan[i].SisaPokok()
		sisaJasa := salinan[i].SisaJasa()
		q.SisaPokok += sisaPokok

		if !jt.After(tgl) {
			// Angsuran sudah jatuh tempo (termasuk jatuh tempo hari ini)
			hari, _, denda := hitungDendaTerutang(salinan[i], tgl, dendaPerHari)
			if denda > 0 {
				q.DendaTerutang += denda
				salinan[i].DendaTerbayar += denda
				q.Alokasi = append(q.Alokasi, ItemAlokasi{
					JadwalID:      salinan[i].ID,
					AngsuranKe:    salinan[i].AngsuranKe,
					Komponen:      "DENDA",
					Jumlah:        denda,
					HariTerlambat: hari,
				})
			}
			if sisaJasa > 0 {
				q.TunggakanJasa += sisaJasa
				salinan[i].JasaTerbayar += sisaJasa
				q.Alokasi = append(q.Alokasi, ItemAlokasi{
					JadwalID:      salinan[i].ID,
					AngsuranKe:    salinan[i].AngsuranKe,
					Komponen:      "JASA",
					Jumlah:        sisaJasa,
					HariTerlambat: hari,
				})
			}
		} else if !sudahJasaBerjalan {
			// Angsuran terdekat yang belum jatuh tempo -> jasa satu bulan berjalan (BR-30)
			sudahJasaBerjalan = true
			if sisaJasa > 0 {
				q.JasaBulanBerjalan += sisaJasa
				salinan[i].JasaTerbayar += sisaJasa
				q.Alokasi = append(q.Alokasi, ItemAlokasi{
					JadwalID:   salinan[i].ID,
					AngsuranKe: salinan[i].AngsuranKe,
					Komponen:   "JASA",
					Jumlah:     sisaJasa,
				})
			}
		} else {
			// Jasa bulan-bulan berikutnya dibebaskan (BR-31)
			q.JasaDibebaskan += sisaJasa
			salinan[i].JasaDibebaskan += sisaJasa
		}

		if sisaPokok > 0 {
			salinan[i].PokokTerbayar += sisaPokok
			q.Alokasi = append(q.Alokasi, ItemAlokasi{
				JadwalID:   salinan[i].ID,
				AngsuranKe: salinan[i].AngsuranKe,
				Komponen:   "POKOK",
				Jumlah:     sisaPokok,
			})
		}

		salinan[i].Status = "LUNAS_DIPERCEPAT"
		salinan[i].TanggalLunas = tgl
	}

	q.BiayaAdmin = int64(math.Round(float64(q.SisaPokok) * biayaAdminPersen / 100.0))
	if q.BiayaAdmin > 0 {
		q.Alokasi = append(q.Alokasi, ItemAlokasi{
			Komponen: "BIAYA_ADMIN",
			Jumlah:   q.BiayaAdmin,
		})
	}
	q.TotalPelunasan = q.SisaPokok + q.JasaBulanBerjalan + q.BiayaAdmin + q.TunggakanJasa + q.DendaTerutang
	q.JadwalBaru = salinan
	return q, nil
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
