package main

import (
	"bytes"
	"html/template"
	"testing"
	"time"
)

func TestSemuaTemplateTerRenderTanpaGalat(t *testing.T) {
	pengurus := &Pengguna{ID: 1, Username: "admin", Nama: "Pengurus 1", Peran: peranPengurus, Aktif: true, CreatedAt: time.Now()}
	pengawas := &Pengguna{ID: 2, Username: "pengawas", Nama: "Pengawas 1", Peran: peranPengawas, Aktif: true, CreatedAt: time.Now()}
	tgl := tglTest(2026, time.November, 10)
	anggota := Anggota{ID: 1, Nomor: "KKS-0001", Nama: "Budi Santoso", NIK: "20180312", Departemen: "Produksi", Kontak: "08123", TanggalDaftar: tgl, Status: "AKTIF"}
	pinjaman := Pinjaman{
		ID: 1, NoPinjaman: "PJM-202611-0001", AnggotaID: 1, NomorAnggota: "KKS-0001", NamaAnggota: "Budi Santoso",
		Departemen: "Produksi", JumlahPinjaman: 5000000, TenorBulan: 10, Tujuan: "Pendidikan", BatasPinjaman: 5100000,
		TarifJasaPersen: 1.0, DendaPerHari: 2000, BiayaAdminPersen: 2.0, Status: "AKTIF",
		TanggalPengajuan: tgl, TanggalPencairan: tgl, MetodePencairan: "Transfer",
	}
	jadwal := buatJadwalAngsuran(5000000, 10, 1.0, tgl)
	ringkasan := hitungRingkasanPinjaman(jadwal, tgl.AddDate(0, 1, 5), 2000)
	kuotasi, _ := hitungKuotasiPelunasan(jadwal, tgl, 2000, 2.0)
	alok, _ := hitungAlokasiPembayaran(jadwal, tgl, 2000, 550000)

	cases := []struct {
		nama string
		tpl  *template.Template
		user *Pengguna
		data any
	}{
		{"home", tplHome, pengurus, HalamanDashboard{Grafik6Bulan: []BatangBulanan{{Bulan: "2026-11", PendapatanJasa: 100000, TinggiJasaPct: 50}}}},
		{"login", tplLogin, nil, LoginForm{Username: "admin"}},
		{"pengguna_list", tplPengguna, pengurus, []Pengguna{*pengurus, *pengawas}},
		{"pengguna_form", tplPenggunaForm, pengurus, PenggunaForm{Judul: "Tambah", Action: "/pengguna", Pengguna: *pengurus}},
		{"pengguna_reset", tplPenggunaReset, pengurus, PenggunaForm{Judul: "Reset", Action: "/pengguna/1/reset", Pengguna: *pengawas}},
		{"audit", tplAudit, pengurus, HalamanAudit{Daftar: []AuditLog{{ID: 1, Waktu: tgl, Username: "admin", Aksi: "LOGIN", Tabel: "pengguna", RekamanID: 1}}, Halaman: 1, JumlahHalaman: 1}},
		{"parameter", tplParameter, pengurus, HalamanParameter{Daftar: parameterDefault()}},
		{"anggota_list", tplAnggota, pengawas, HalamanAnggota{Daftar: []AnggotaRingkas{{Anggota: anggota, TotalSimpanan: 500000, PokokLengkap: true, StatusPinjaman: "lancar"}}, Halaman: 1, JumlahHalaman: 1}},
		{"anggota_form", tplAnggotaForm, pengurus, AnggotaForm{Judul: "Tambah", Action: "/anggota", Anggota: anggota, Baru: true, Pokok: true}},
		{"anggota_detail", tplAnggotaDetail, pengurus, DetailAnggota{Anggota: anggota, PokokLengkap: true, Pokok: 500000, Total: 500000, Buku: []MutasiSimpanan{{ID: 1, Tanggal: tgl, NomorBukti: "SMP-1", Jenis: "POKOK", Arah: "SETOR", Jumlah: 500000, Status: "VALID", Saldo: 500000}}, Pinjaman: []RiwayatPinjaman{{ID: 1, NoPinjaman: "PJM-1", TanggalPengajuan: tgl, Jumlah: 5000000, Tenor: 10, Status: "AKTIF"}}}},
		{"anggota_impor", tplAnggotaImpor, pengurus, HalamanImpor{Baris: []BarisImpor{{No: 2, Anggota: anggota, Pokok: true, Wajib: 100000, Sukarela: 50000}}}},
		{"simpanan_list", tplSimpanan, pengurus, HalamanSimpanan{Daftar: []TransaksiSimpanan{{ID: 1, NomorBukti: "SMP-1", AnggotaID: 1, NomorAnggota: "KKS-0001", NamaAnggota: "Budi", Jenis: "WAJIB", Arah: "SETOR", Periode: "2026-11", Jumlah: 100000, Tanggal: tgl, Status: "VALID"}}, Halaman: 1, JumlahHalaman: 1}},
		{"simpanan_form", tplSimpananForm, pengurus, FormSimpanan{AnggotaList: []AnggotaRingkasPilihan{{ID: 1, Nomor: "KKS-0001", Nama: "Budi"}}, Info: &InfoSimpananAnggota{Anggota: anggota, PeriodeBelum: []string{"2026-11"}}, Param: parameterBisnisDefault(), AnggotaID: 1, Arah: "SETOR", Jenis: "WAJIB", Tanggal: tgl}},
		{"simpanan_multi", tplSimpananMulti, pengurus, FormWajibMulti{Info: &InfoSimpananAnggota{Anggota: anggota, PeriodePilihan: []string{"2026-11"}}, Param: parameterBisnisDefault(), AnggotaID: 1, PeriodeTerpilih: map[string]bool{"2026-11": true}, Tanggal: tgl}},
		{"simpanan_kuitansi", tplSimpananKuitansi, pengawas, HalamanKuitansiSimpanan{Transaksi: TransaksiSimpanan{ID: 1, NomorBukti: "SMP-1", AnggotaID: 1, Tanggal: tgl, Jenis: "POKOK", Arah: "SETOR", Jumlah: 500000, Status: "VALID"}}},
		{"simpanan_buku", tplSimpananBuku, pengawas, HalamanBukuSimpanan{Anggota: anggota, Mutasi: []MutasiSimpanan{{ID: 1, Tanggal: tgl, NomorBukti: "SMP-1", Jenis: "POKOK", Arah: "SETOR", Jumlah: 500000, Status: "VALID", Saldo: 500000}}, WajibTunggak: []string{"2026-11"}}},
		{"pinjaman_list", tplPinjaman, pengawas, HalamanPinjaman{Daftar: []PinjamanRingkas{{Pinjaman: pinjaman, SisaPokok: 5000000}}, Halaman: 1, JumlahHalaman: 1}},
		{"pinjaman_form", tplPinjamanForm, pengurus, FormPinjaman{Info: &InfoBatasAnggota{Anggota: anggota, PokokLengkap: true, BatasPinjaman: 5100000}, Param: parameterBisnisDefault(), AnggotaID: 1, Jumlah: 5000000, Tenor: 10, TanggalPengajuan: tgl, Simulasi: jadwal}},
		{"pinjaman_simulasi", tplPinjamanSimulasi, pengawas, HalamanSimulasi{Param: parameterBisnisDefault(), Jumlah: 5000000, Tenor: 10, Tanggal: tgl, Jadwal: jadwal}},
		{"pinjaman_detail", tplPinjamanDetail, pengurus, DetailPinjaman{Pinjaman: pinjaman, Ringkasan: ringkasan, KuotasiInfo: &kuotasi, Pembayaran: []PembayaranRingkas{{ID: 1, NoBukti: "BYR-1", Tanggal: tgl, Jumlah: 550000, Status: "VALID"}}}},
		{"pinjaman_cairkan", tplPinjamanCairkan, pengurus, buatFormCairkan(pinjaman, tgl, "Transfer", "Rek gaji", "")},
		{"pinjaman_bukti", tplPinjamanBukti, pengawas, DetailPinjaman{Pinjaman: pinjaman, Ringkasan: ringkasan}},
		{"pinjaman_pelunasan", tplPinjamanPelunasan, pengurus, HalamanPelunasan{Pinjaman: pinjaman, Ringkasan: ringkasan, Kuotasi: &kuotasi, Tanggal: tgl, Metode: "Transfer"}},
		{"pembayaran_list", tplPembayaran, pengawas, HalamanPembayaran{Daftar: []PembayaranDaftarItem{{PembayaranRingkas: PembayaranRingkas{ID: 1, NoBukti: "BYR-1", Tanggal: tgl, Jumlah: 550000, Status: "VALID"}, PinjamanID: 1, NoPinjaman: "PJM-1", AnggotaID: 1}}, Halaman: 1, JumlahHalaman: 1}},
		{"pembayaran_form", tplPembayaranForm, pengurus, FormPembayaran{Pinjaman: &pinjaman, Ringkasan: &ringkasan, Pratinjau: &alok, PratinjauBaris: kelompokkanAlokasi(alok.Alokasi), PinjamanID: 1, TanggalBayar: tgl, Jumlah: 550000, Metode: "Tunai"}},
		{"pembayaran_kuitansi", tplPembayaranKuitansi, pengawas, HalamanKuitansiPembayaran{Pembayaran: PembayaranRingkas{ID: 1, NoBukti: "BYR-1", Tanggal: tgl, Jumlah: 550000, Status: "VALID"}, Pinjaman: pinjaman, Ringkasan: ringkasan, Alokasi: []AlokasiDetail{{Komponen: "POKOK", Jumlah: 500000}}}},
		{"laporan_kartu", tplLaporanKartu, pengawas, HalamanKartuPinjaman{Pinjaman: pinjaman, Ringkasan: ringkasan, KuotasiInfo: &kuotasi, TanggalCetak: tgl}},
		{"laporan_tunggakan", tplLaporanTunggakan, pengawas, HalamanLaporanTunggakan{Tanggal: tgl, Daftar: []ItemTunggakan{{PinjamanID: 1, NoPinjaman: "PJM-1", AnggotaID: 1, NomorAnggota: "KKS-0001", NamaAnggota: "Budi", Departemen: "Produksi", JumlahMenunggak: 1, HariTerlambat: 5, TotalTunggakan: 560000}}}},
		{"laporan_pendapatan", tplLaporanPendapatan, pengawas, HalamanLaporanPendapatan{Dari: "2026-06", Sampai: "2026-11", Bulanan: []BatangBulanan{{Bulan: "2026-11", PendapatanJasa: 50000, TinggiJasaPct: 100}}, Rincian: []KelompokRincianBulan{{Bulan: "2026-11", Transaksi: []RincianTransaksiPendapatan{{Tanggal: tgl, NoBukti: "BYR-1"}}}}}},
		{"laporan_simpanan", tplLaporanSimpanan, pengawas, HalamanRekapSimpanan{Daftar: []ItemRekapSimpanan{{AnggotaID: 1, NomorAnggota: "KKS-0001", Nama: "Budi", Pokok: 500000, Total: 500000}}}},
	}

	for _, tc := range cases {
		t.Run(tc.nama, func(t *testing.T) {
			var buf bytes.Buffer
			if err := tc.tpl.ExecuteTemplate(&buf, "layout", Halaman{User: tc.user, Data: tc.data}); err != nil {
				t.Fatalf("gagal render %s: %v", tc.nama, err)
			}
			if buf.Len() == 0 {
				t.Fatalf("output %s kosong", tc.nama)
			}
		})
	}
}

func TestRouterTanpaKonflik(t *testing.T) {
	mux := buatRouter(nil)
	if mux == nil {
		t.Fatal("mux nil")
	}
}
