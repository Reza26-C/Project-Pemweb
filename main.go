package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/joho/godotenv"
)

// wib dipakai untuk menentukan tanggal bisnis (BR-37), tanpa bergantung pada tzdata di server.
var wib = time.FixedZone("WIB", 7*60*60)

// jumlah baris per halaman pada tabel daftar
const perHalaman = 10

// Halaman adalah data yang diterima semua template lewat layout:
// User untuk header dan sidebar, Data untuk isi halaman (.Data di dalam "content").
type Halaman struct {
	User *Pengguna
	Data any
}

func toInt64(v any) int64 {
	switch x := v.(type) {
	case int:
		return int64(x)
	case int64:
		return x
	case int32:
		return int64(x)
	case float64:
		return int64(x)
	default:
		return 0
	}
}

// rupiah memformat angka jadi "Rp1.234.567" (mendukung int dan int64).
func rupiah(v any) string {
	n := toInt64(v)
	s := strconv.FormatInt(n, 10)
	if n < 0 {
		s = s[1:]
	}
	var hasil []byte
	for i, c := range []byte(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			hasil = append(hasil, '.')
		}
		hasil = append(hasil, c)
	}
	if n < 0 {
		return "-Rp" + string(hasil)
	}
	return "Rp" + string(hasil)
}

func add_one(n int) int {
	return n + 1
}

func add_int64(a, b any) int64 {
	return toInt64(a) + toInt64(b)
}

func minus(a, b any) int64 {
	return toInt64(a) - toInt64(b)
}

func persen(f float64) string {
	s := fmt.Sprintf("%.2f", f)
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	return s + "%"
}

var namaBulanSingkat = []string{
	"", "Jan", "Feb", "Mar", "Apr", "Mei", "Jun",
	"Jul", "Agu", "Sep", "Okt", "Nov", "Des",
}

// bulanIndo mengubah "2026-10" menjadi "Okt 2026".
func bulanIndo(ym string) string {
	if len(ym) != 7 || ym[4] != '-' {
		return ym
	}
	b, err := strconv.Atoi(ym[5:7])
	if err != nil || b < 1 || b > 12 {
		return ym
	}
	return namaBulanSingkat[b] + " " + ym[:4]
}

// tanggal memformat tanggal bisnis sebagai dd/mm/yyyy sesuai NFR Kegunaan.
func tanggal(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Format("02/01/2006")
}

func waktu(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.In(wib).Format("02/01/2006 15:04")
}

// iso dipakai untuk value <input type="date">
func iso(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02")
}

var funcs = template.FuncMap{
	"rupiah":    rupiah,
	"add_one":   add_one,
	"add_int64": add_int64,
	"minus":     minus,
	"persen":    persen,
	"bulanIndo": bulanIndo,
	"tanggal":   tanggal,
	"waktu":     waktu,
	"iso":       iso,
}

// parseHalaman menggabungkan layout dengan satu halaman konten.
func parseHalaman(file string) *template.Template {
	return template.Must(template.New("layout").Funcs(funcs).ParseFiles(
		"templates/layout.html",
		"templates/header.html",
		"templates/sidebar.html",
		"templates/footer.html",
		"templates/paginasi.html",
		"templates/"+file,
	))
}

var (
	tplHome          = parseHalaman("home.html")
	tplLogin         = parseHalaman("login.html")
	tplPengguna      = parseHalaman("pengguna/list.html")
	tplPenggunaForm  = parseHalaman("pengguna/form.html")
	tplPenggunaReset = parseHalaman("pengguna/reset.html")
	tplAudit         = parseHalaman("audit/list.html")
	tplParameter     = parseHalaman("parameter/index.html")
	tplAnggota          = parseHalaman("anggota/list.html")
	tplAnggotaForm      = parseHalaman("anggota/form.html")
	tplAnggotaDetail    = parseHalaman("anggota/detail.html")
	tplAnggotaImpor     = parseHalaman("anggota/impor.html")
	tplSimpanan         = parseHalaman("simpanan/list.html")
	tplSimpananForm     = parseHalaman("simpanan/form.html")
	tplSimpananMulti    = parseHalaman("simpanan/wajib_multi.html")
	tplSimpananKuitansi = parseHalaman("simpanan/kuitansi.html")
	tplSimpananBuku     = parseHalaman("simpanan/buku.html")
	tplPinjaman         = parseHalaman("pinjaman/list.html")
	tplPinjamanForm     = parseHalaman("pinjaman/form.html")
	tplPinjamanSimulasi = parseHalaman("pinjaman/simulasi.html")
	tplPinjamanDetail    = parseHalaman("pinjaman/detail.html")
	tplPinjamanCairkan   = parseHalaman("pinjaman/cairkan.html")
	tplPinjamanBukti     = parseHalaman("pinjaman/bukti.html")
	tplPinjamanPelunasan = parseHalaman("pinjaman/pelunasan.html")
	tplPembayaran         = parseHalaman("pembayaran/list.html")
	tplPembayaranForm     = parseHalaman("pembayaran/form.html")
	tplPembayaranKuitansi = parseHalaman("pembayaran/kuitansi.html")
	tplLaporanKartu       = parseHalaman("laporan/kartu_pinjaman.html")
	tplLaporanTunggakan   = parseHalaman("laporan/tunggakan.html")
	tplLaporanPendapatan  = parseHalaman("laporan/pendapatan.html")
	tplLaporanSimpanan    = parseHalaman("laporan/simpanan.html")
)

// render menjalankan layout dengan pengguna yang sedang login (jika ada).
func render(w http.ResponseWriter, r *http.Request, tpl *template.Template, data any) {
	err := tpl.ExecuteTemplate(w, "layout", Halaman{User: penggunaDariRequest(r), Data: data})
	if err != nil {
		log.Println("error render:", err)
	}
}

func main() {
	_ = godotenv.Load()

	dsn := os.Getenv("DB_DSN")
	if dsn == "" {
		log.Fatal("DB_DSN belum di-set (lihat .env.example)")
	}
	if m, err := strconv.Atoi(os.Getenv("SESI_MENIT")); err == nil && m > 0 {
		sesiTimeout = time.Duration(m) * time.Minute
	}

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		log.Fatal("tidak bisa konek ke database: ", err)
	}
	if err := buatPenggunaAwal(ctx, db); err != nil {
		log.Fatal(err)
	}
	if err := pastikanParameterAwal(ctx, db); err != nil {
		log.Fatal(err)
	}

	mux := buatRouter(db)

	log.Println("server jalan di http://localhost:8080")
	log.Fatal(http.ListenAndServe(":8080", mux))
}

func buatRouter(db *sql.DB) *http.ServeMux {
	mux := http.NewServeMux()

	// Modul A: login, pengguna, audit log
	mux.HandleFunc("GET /login", loginFormHandler)
	mux.HandleFunc("POST /login", loginProsesHandler(db))
	mux.HandleFunc("POST /logout", logoutHandler(db))

	mux.HandleFunc("GET /{$}", wajibLogin(db, dashboardHandler(db)))

	mux.HandleFunc("GET /pengguna", wajibPengurus(db, penggunaHandler(db)))
	mux.HandleFunc("GET /pengguna/form", wajibPengurus(db, penggunaFormHandler))
	mux.HandleFunc("POST /pengguna", wajibPengurus(db, penggunaSimpanHandler(db)))
	mux.HandleFunc("POST /pengguna/{id}/status", wajibPengurus(db, penggunaStatusHandler(db)))
	mux.HandleFunc("GET /pengguna/{id}/reset", wajibPengurus(db, penggunaResetFormHandler(db)))
	mux.HandleFunc("POST /pengguna/{id}/reset", wajibPengurus(db, penggunaResetHandler(db)))

	// FR-A04 & Matriks Akses: audit log hanya boleh diakses oleh PENGURUS
	mux.HandleFunc("GET /audit", wajibPengurus(db, auditHandler(db)))

	// Modul I: parameter bisnis (khusus PENGURUS)
	mux.HandleFunc("GET /parameter", wajibPengurus(db, parameterHandler(db)))
	mux.HandleFunc("POST /parameter", wajibPengurus(db, parameterSimpanHandler(db)))

	// Modul B: anggota. PENGAWAS hanya boleh melihat (GET), semua aksi tulis khusus PENGURUS.
	mux.HandleFunc("GET /anggota", wajibLogin(db, anggotaHandler(db)))
	mux.HandleFunc("GET /anggota/form", wajibPengurus(db, anggotaFormHandler))
	mux.HandleFunc("POST /anggota", wajibPengurus(db, anggotaSimpanHandler(db)))
	mux.HandleFunc("GET /anggota/impor", wajibPengurus(db, anggotaImporFormHandler))
	mux.HandleFunc("POST /anggota/impor/pratinjau", wajibPengurus(db, anggotaImporPratinjauHandler(db)))
	mux.HandleFunc("POST /anggota/impor/simpan", wajibPengurus(db, anggotaImporSimpanHandler(db)))
	mux.HandleFunc("GET /anggota/{id}", wajibLogin(db, anggotaDetailHandler(db)))
	mux.HandleFunc("GET /anggota/{id}/edit", wajibPengurus(db, anggotaEditFormHandler(db)))
	mux.HandleFunc("POST /anggota/{id}/edit", wajibPengurus(db, anggotaUpdateHandler(db)))
	mux.HandleFunc("POST /anggota/{id}/status", wajibPengurus(db, anggotaStatusHandler(db)))
	mux.HandleFunc("GET /anggota/{id}/buku", wajibLogin(db, anggotaBukuHandler(db)))

	// Modul C: simpanan
	mux.HandleFunc("GET /simpanan", wajibLogin(db, simpananHandler(db)))
	mux.HandleFunc("GET /simpanan/form", wajibPengurus(db, simpananFormHandler(db)))
	mux.HandleFunc("POST /simpanan", wajibPengurus(db, simpananSimpanHandler(db)))
	mux.HandleFunc("GET /simpanan/wajib-multi", wajibPengurus(db, wajibMultiFormHandler(db)))
	mux.HandleFunc("POST /simpanan/wajib-multi", wajibPengurus(db, wajibMultiSimpanHandler(db)))
	mux.HandleFunc("POST /simpanan/{id}/batal", wajibPengurus(db, simpananBatalHandler(db)))
	mux.HandleFunc("GET /simpanan/{id}/kuitansi", wajibLogin(db, simpananKuitansiHandler(db)))

	// Modul D & E: pinjaman & jadwal angsuran
	mux.HandleFunc("GET /pinjaman", wajibLogin(db, pinjamanHandler(db)))
	mux.HandleFunc("GET /pinjaman/simulasi", wajibLogin(db, pinjamanSimulasiHandler(db)))
	mux.HandleFunc("GET /pinjaman/form", wajibPengurus(db, pinjamanFormHandler(db)))
	mux.HandleFunc("POST /pinjaman", wajibPengurus(db, pinjamanSimpanHandler(db)))
	mux.HandleFunc("GET /pinjaman/{id}", wajibLogin(db, pinjamanDetailHandler(db)))
	mux.HandleFunc("POST /pinjaman/{id}/setuju", wajibPengurus(db, pinjamanSetujuHandler(db)))
	mux.HandleFunc("POST /pinjaman/{id}/tolak", wajibPengurus(db, pinjamanTolakHandler(db)))
	mux.HandleFunc("POST /pinjaman/{id}/batal", wajibPengurus(db, pinjamanBatalHandler(db)))
	mux.HandleFunc("GET /pinjaman/{id}/cairkan", wajibPengurus(db, pinjamanCairkanFormHandler(db)))
	mux.HandleFunc("POST /pinjaman/{id}/cairkan", wajibPengurus(db, pinjamanCairkanProsesHandler(db)))
	mux.HandleFunc("GET /pinjaman/{id}/bukti", wajibLogin(db, pinjamanBuktiHandler(db)))
	mux.HandleFunc("GET /pinjaman/{id}/pelunasan", wajibPengurus(db, pelunasanFormHandler(db)))
	mux.HandleFunc("POST /pinjaman/{id}/pelunasan", wajibPengurus(db, pelunasanProsesHandler(db)))

	// Modul F: pembayaran angsuran
	mux.HandleFunc("GET /pembayaran", wajibLogin(db, pembayaranHandler(db)))
	mux.HandleFunc("GET /pembayaran/form", wajibPengurus(db, pembayaranFormHandler(db)))
	mux.HandleFunc("POST /pembayaran", wajibPengurus(db, pembayaranSimpanHandler(db)))
	mux.HandleFunc("GET /pembayaran/{id}/kuitansi", wajibLogin(db, pembayaranKuitansiHandler(db)))
	mux.HandleFunc("POST /pembayaran/{id}/batal", wajibPengurus(db, pembayaranBatalHandler(db)))

	// Modul H: laporan
	mux.HandleFunc("GET /pinjaman/{id}/kartu", wajibLogin(db, kartuPinjamanHandler(db)))
	mux.HandleFunc("GET /laporan/tunggakan", wajibLogin(db, laporanTunggakanHandler(db)))
	mux.HandleFunc("GET /laporan/pendapatan", wajibLogin(db, laporanPendapatanHandler(db)))
	mux.HandleFunc("GET /laporan/simpanan", wajibLogin(db, laporanSimpananHandler(db)))

	return mux
}

// handleError: data tidak ada -> 404, selain itu 500 (detail hanya di log).
func handleError(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "Data tidak ditemukan", http.StatusNotFound)
		return
	}
	log.Println("error:", err)
	http.Error(w, "Terjadi kesalahan pada server", http.StatusInternalServerError)
}

// isDuplikat true bila MySQL menolak karena nilai UNIQUE sudah ada (error 1062).
func isDuplikat(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == 1062
}

// hitungHalaman menghitung jumlah halaman dan menjepit nomor halaman ke rentang yang valid.
func hitungHalaman(total, halaman int) (jumlah, saatIni int) {
	jumlah = (total + perHalaman - 1) / perHalaman
	if jumlah == 0 {
		jumlah = 1
	}
	if halaman > jumlah {
		halaman = jumlah
	}
	if halaman < 1 {
		halaman = 1
	}
	return jumlah, halaman
}

// nomorHalaman membaca ?halaman=N dari URL (0 bila tidak ada atau tidak valid).
func nomorHalaman(r *http.Request) int {
	h, _ := strconv.Atoi(r.URL.Query().Get("halaman"))
	return h
}

// linkHalaman membuat link ke halaman tertentu dengan tetap membawa filter yang aktif.
// Hasilnya template.URL karena sudah dirangkai aman lewat url.Values.Encode.
func linkHalaman(dasar string, filter url.Values, halaman int) template.URL {
	salinan := url.Values{}
	for k, v := range filter {
		salinan[k] = v
	}
	salinan.Set("halaman", strconv.Itoa(halaman))
	return template.URL(dasar + "?" + salinan.Encode())
}
