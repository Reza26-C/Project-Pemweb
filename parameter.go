package main

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ===== Modul I: parameter bisnis (FR-I01, BR-12) =====

type Parameter struct {
	Kode      string
	Nama      string
	Nilai     float64
	Satuan    string
	UpdatedAt time.Time
}

type ParameterBisnis struct {
	SimpananPokok          int64
	SimpananWajib          int64
	BatasPinjamanKali      int64
	TenorMin               int
	TenorMax               int
	KelipatanPinjaman      int64
	TarifJasaPersen        float64
	DendaPerHari           int64
	BiayaAdminPelunasanPct float64
}

type HalamanParameter struct {
	Daftar []Parameter
	Pesan  string
	Sukses string
}

func parameterDefault() []Parameter {
	return []Parameter{
		{Kode: "SIMPANAN_POKOK", Nama: "Simpanan Pokok", Nilai: 500000, Satuan: "Rupiah"},
		{Kode: "SIMPANAN_WAJIB", Nama: "Simpanan Wajib Bulanan", Nilai: 100000, Satuan: "Rupiah"},
		{Kode: "BATAS_PINJAMAN_KALI", Nama: "Pengali Batas Pinjaman", Nilai: 3, Satuan: "Kali"},
		{Kode: "TENOR_MIN", Nama: "Tenor Minimum", Nilai: 6, Satuan: "Bulan"},
		{Kode: "TENOR_MAX", Nama: "Tenor Maksimum", Nilai: 24, Satuan: "Bulan"},
		{Kode: "KELIPATAN_PINJAMAN", Nama: "Kelipatan Jumlah Pinjaman", Nilai: 100000, Satuan: "Rupiah"},
		{Kode: "TARIF_JASA_PERSEN", Nama: "Tarif Jasa Pinjaman Flat", Nilai: 1.00, Satuan: "Persen/Bulan"},
		{Kode: "DENDA_PER_HARI", Nama: "Denda Keterlambatan per Hari", Nilai: 2000, Satuan: "Rupiah/Hari"},
		{Kode: "BIAYA_ADMIN_PELUNASAN_PERSEN", Nama: "Biaya Admin Pelunasan Dipercepat", Nilai: 2.00, Satuan: "Persen"},
	}
}

func parameterBisnisDefault() ParameterBisnis {
	return ParameterBisnis{
		SimpananPokok:          500000,
		SimpananWajib:          100000,
		BatasPinjamanKali:      3,
		TenorMin:               6,
		TenorMax:               24,
		KelipatanPinjaman:      100000,
		TarifJasaPersen:        1.00,
		DendaPerHari:           2000,
		BiayaAdminPelunasanPct: 2.00,
	}
}

// pastikanParameterAwal mengisi nilai parameter default bila tabel parameter belum lengkap.
func pastikanParameterAwal(ctx context.Context, db *sql.DB) error {
	now := time.Now()
	for _, p := range parameterDefault() {
		_, err := db.ExecContext(ctx,
			"INSERT IGNORE INTO parameter (kode, nama, nilai, satuan, updated_at) VALUES (?, ?, ?, ?, ?)",
			p.Kode, p.Nama, p.Nilai, p.Satuan, now,
		)
		if err != nil {
			return err
		}
	}
	return nil
}

func ambilSemuaParameter(ctx context.Context, db *sql.DB) ([]Parameter, error) {
	rows, err := db.QueryContext(ctx,
		"SELECT kode, nama, nilai, satuan, updated_at FROM parameter ORDER BY kode")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var daftar []Parameter
	for rows.Next() {
		var p Parameter
		if err := rows.Scan(&p.Kode, &p.Nama, &p.Nilai, &p.Satuan, &p.UpdatedAt); err != nil {
			return nil, err
		}
		daftar = append(daftar, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(daftar) == 0 {
		return parameterDefault(), nil
	}
	return daftar, nil
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func ambilPetaParameter(ctx context.Context, q queryer) (map[string]float64, error) {
	peta := map[string]float64{}
	for _, p := range parameterDefault() {
		peta[p.Kode] = p.Nilai
	}
	rows, err := q.QueryContext(ctx, "SELECT kode, nilai FROM parameter")
	if err != nil {
		return peta, err
	}
	defer rows.Close()
	for rows.Next() {
		var kode string
		var nilai float64
		if err := rows.Scan(&kode, &nilai); err != nil {
			return peta, err
		}
		peta[kode] = nilai
	}
	return peta, rows.Err()
}

func ambilParameterBisnis(ctx context.Context, q queryer) (ParameterBisnis, error) {
	pb := parameterBisnisDefault()
	peta, err := ambilPetaParameter(ctx, q)
	if err != nil {
		return pb, err
	}
	if v := int64(math.Round(peta["SIMPANAN_POKOK"])); v > 0 {
		pb.SimpananPokok = v
	}
	if v := int64(math.Round(peta["SIMPANAN_WAJIB"])); v > 0 {
		pb.SimpananWajib = v
	}
	if v := int64(math.Round(peta["BATAS_PINJAMAN_KALI"])); v > 0 {
		pb.BatasPinjamanKali = v
	}
	if v := int(math.Round(peta["TENOR_MIN"])); v > 0 {
		pb.TenorMin = v
	}
	if v := int(math.Round(peta["TENOR_MAX"])); v > 0 {
		pb.TenorMax = v
	}
	if v := int64(math.Round(peta["KELIPATAN_PINJAMAN"])); v > 0 {
		pb.KelipatanPinjaman = v
	}
	if peta["TARIF_JASA_PERSEN"] > 0 {
		pb.TarifJasaPersen = peta["TARIF_JASA_PERSEN"]
	}
	if v := int64(math.Round(peta["DENDA_PER_HARI"])); v >= 0 {
		pb.DendaPerHari = v
	}
	if peta["BIAYA_ADMIN_PELUNASAN_PERSEN"] >= 0 {
		pb.BiayaAdminPelunasanPct = peta["BIAYA_ADMIN_PELUNASAN_PERSEN"]
	}
	return pb, nil
}

func parameterHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		daftar, err := ambilSemuaParameter(r.Context(), db)
		if err != nil {
			handleError(w, err)
			return
		}
		sukses := ""
		if r.URL.Query().Get("sukses") == "1" {
			sukses = "Perubahan parameter berhasil disimpan dan dicatat ke audit log."
		}
		render(w, r, tplParameter, HalamanParameter{Daftar: daftar, Sukses: sukses})
	}
}

func parameterSimpanHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		daftar, err := ambilSemuaParameter(r.Context(), db)
		if err != nil {
			handleError(w, err)
			return
		}

		nilaiBaru := map[string]float64{}
		for i, p := range daftar {
			raw := strings.TrimSpace(r.PostFormValue("nilai_" + p.Kode))
			raw = strings.ReplaceAll(raw, ",", ".")
			v, err := strconv.ParseFloat(raw, 64)
			if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
				w.WriteHeader(http.StatusBadRequest)
				render(w, r, tplParameter, HalamanParameter{
					Daftar: daftar,
					Pesan:  fmt.Sprintf("Nilai parameter %q harus berupa angka lebih dari nol", p.Nama),
				})
				return
			}
			if (p.Kode == "TARIF_JASA_PERSEN" || p.Kode == "BIAYA_ADMIN_PELUNASAN_PERSEN") && v > 100 {
				w.WriteHeader(http.StatusBadRequest)
				render(w, r, tplParameter, HalamanParameter{
					Daftar: daftar,
					Pesan:  fmt.Sprintf("Nilai persentase %q tidak boleh melebihi 100%%", p.Nama),
				})
				return
			}
			nilaiBaru[p.Kode] = v
			daftar[i].Nilai = v
		}

		if nilaiBaru["TENOR_MIN"] > nilaiBaru["TENOR_MAX"] {
			w.WriteHeader(http.StatusBadRequest)
			render(w, r, tplParameter, HalamanParameter{
				Daftar: daftar,
				Pesan:  "Tenor minimum tidak boleh lebih besar dari tenor maksimum",
			})
			return
		}

		if err := simpanPerubahanParameter(r.Context(), db, penggunaDariRequest(r), nilaiBaru); err != nil {
			handleError(w, err)
			return
		}
		http.Redirect(w, r, "/parameter?sukses=1", http.StatusSeeOther)
	}
}

func simpanPerubahanParameter(ctx context.Context, db *sql.DB, pelaku *Pengguna, nilaiBaru map[string]float64) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, "SELECT kode, nama, nilai, satuan, updated_at FROM parameter FOR UPDATE")
	if err != nil {
		return err
	}
	var lama []Parameter
	for rows.Next() {
		var p Parameter
		if err := rows.Scan(&p.Kode, &p.Nama, &p.Nilai, &p.Satuan, &p.UpdatedAt); err != nil {
			rows.Close()
			return err
		}
		lama = append(lama, p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	now := time.Now()
	for _, p := range lama {
		baru, ada := nilaiBaru[p.Kode]
		if !ada || baru == p.Nilai {
			continue
		}
		if _, err := tx.ExecContext(ctx, "UPDATE parameter SET nilai = ?, updated_at = ? WHERE kode = ?", baru, now, p.Kode); err != nil {
			return err
		}
		sesudah := p
		sesudah.Nilai = baru
		sesudah.UpdatedAt = now
		if err := catatAudit(ctx, tx, pelaku, "UBAH", "parameter", 0, p, sesudah, p.Kode); err != nil {
			return err
		}
	}
	return tx.Commit()
}
