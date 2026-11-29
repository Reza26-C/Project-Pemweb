CREATE TABLE pengguna (
    id            INT AUTO_INCREMENT PRIMARY KEY,
    username      VARCHAR(50)  NOT NULL UNIQUE,
    nama          VARCHAR(100) NOT NULL,
    password_hash VARCHAR(255) NOT NULL,
    peran         ENUM('PENGURUS', 'PENGAWAS') NOT NULL,
    aktif         TINYINT(1)   NOT NULL DEFAULT 1,
    created_at    DATETIME     NOT NULL
);

CREATE TABLE sesi (
    token          CHAR(64)  PRIMARY KEY,
    pengguna_id    INT       NOT NULL,
    terakhir_aktif DATETIME  NOT NULL,
    created_at     DATETIME  NOT NULL,
    FOREIGN KEY (pengguna_id) REFERENCES pengguna (id)
);

CREATE TABLE audit_log (
    id          BIGINT AUTO_INCREMENT PRIMARY KEY,
    waktu       DATETIME     NOT NULL,
    pengguna_id INT          NULL,
    username    VARCHAR(50)  NOT NULL,
    aksi        VARCHAR(30)  NOT NULL,
    tabel       VARCHAR(50)  NOT NULL,
    rekaman_id  BIGINT       NOT NULL,
    sebelum     JSON         NULL,
    sesudah     JSON         NULL,
    keterangan  VARCHAR(255) NOT NULL DEFAULT '',
    INDEX idx_audit_rekaman (tabel, rekaman_id),
    INDEX idx_audit_waktu (waktu),
    FOREIGN KEY (pengguna_id) REFERENCES pengguna (id)
);

CREATE TRIGGER audit_log_tolak_ubah BEFORE UPDATE ON audit_log
    FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'audit_log tidak dapat diubah';
CREATE TRIGGER audit_log_tolak_hapus BEFORE DELETE ON audit_log
    FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'audit_log tidak dapat dihapus';


CREATE TABLE parameter (
    kode       VARCHAR(50)   PRIMARY KEY,
    nama       VARCHAR(100)  NOT NULL,
    nilai      DECIMAL(18,2) NOT NULL,
    satuan     VARCHAR(30)   NOT NULL,
    updated_at DATETIME      NOT NULL
);

INSERT INTO parameter (kode, nama, nilai, satuan, updated_at) VALUES
    ('SIMPANAN_POKOK', 'Simpanan Pokok', 500000.00, 'Rupiah', NOW()),
    ('SIMPANAN_WAJIB', 'Simpanan Wajib Bulanan', 100000.00, 'Rupiah', NOW()),
    ('BATAS_PINJAMAN_KALI', 'Pengali Batas Pinjaman', 3.00, 'Kali', NOW()),
    ('TENOR_MIN', 'Tenor Minimum', 6.00, 'Bulan', NOW()),
    ('TENOR_MAX', 'Tenor Maksimum', 24.00, 'Bulan', NOW()),
    ('KELIPATAN_PINJAMAN', 'Kelipatan Jumlah Pinjaman', 100000.00, 'Rupiah', NOW()),
    ('TARIF_JASA_PERSEN', 'Tarif Jasa Pinjaman Flat', 1.00, 'Persen/Bulan', NOW()),
    ('DENDA_PER_HARI', 'Denda Keterlambatan per Hari', 2000.00, 'Rupiah/Hari', NOW()),
    ('BIAYA_ADMIN_PELUNASAN_PERSEN', 'Biaya Admin Pelunasan Dipercepat', 2.00, 'Persen', NOW());

CREATE TABLE anggota (
    id             INT AUTO_INCREMENT PRIMARY KEY,
    nomor_anggota  VARCHAR(20)  NULL UNIQUE,
    nama           VARCHAR(100) NOT NULL,
    nik            VARCHAR(30)  NOT NULL UNIQUE,
    departemen     VARCHAR(100) NOT NULL,
    kontak         VARCHAR(100) NULL,
    tanggal_daftar DATE         NOT NULL,
    status         ENUM('AKTIF', 'KELUAR') NOT NULL DEFAULT 'AKTIF',
    created_at     DATETIME     NOT NULL
);

CREATE TABLE simpanan (
    id           INT AUTO_INCREMENT PRIMARY KEY,
    nomor_bukti  VARCHAR(30)  NULL UNIQUE,
    anggota_id   INT          NOT NULL,
    jenis        ENUM('POKOK', 'WAJIB', 'SUKARELA') NOT NULL,
    arah         ENUM('SETOR', 'TARIK') NOT NULL DEFAULT 'SETOR',
    periode      CHAR(7)      NULL,
    jumlah       BIGINT       NOT NULL CHECK (jumlah > 0),
    tanggal      DATE         NOT NULL,
    keterangan   VARCHAR(255) NOT NULL DEFAULT '',
    status       ENUM('VALID', 'BATAL') NOT NULL DEFAULT 'VALID',
    alasan_batal VARCHAR(255) NULL,
    created_at   DATETIME     NOT NULL,
    INDEX idx_simpanan_anggota (anggota_id),
    INDEX idx_simpanan_tanggal (tanggal),
    INDEX idx_simpanan_periode (anggota_id, jenis, periode, status),
    FOREIGN KEY (anggota_id) REFERENCES anggota (id)
);

CREATE TABLE pinjaman (
    id                  INT AUTO_INCREMENT PRIMARY KEY,
    no_pinjaman         VARCHAR(30)   NULL UNIQUE,
    anggota_id          INT           NOT NULL,
    jumlah_pinjaman     BIGINT        NOT NULL CHECK (jumlah_pinjaman > 0),
    tenor_bulan         INT           NOT NULL CHECK (tenor_bulan > 0),
    tujuan              VARCHAR(255)  NOT NULL DEFAULT '',
    batas_pinjaman      BIGINT        NOT NULL,
    tarif_jasa_persen   DECIMAL(10,2) NOT NULL,
    denda_per_hari      BIGINT        NOT NULL,
    biaya_admin_persen  DECIMAL(10,2) NOT NULL,
    status              ENUM('DIAJUKAN', 'DISETUJUI', 'DITOLAK', 'DIBATALKAN', 'AKTIF', 'LUNAS') NOT NULL DEFAULT 'DIAJUKAN',
    alasan_status       VARCHAR(255)  NULL,
    tanggal_pengajuan   DATE          NOT NULL,
    disetujui_oleh      INT           NULL,
    tanggal_disetujui   DATE          NULL,
    tanggal_pencairan   DATE          NULL,
    metode_pencairan    VARCHAR(50)   NULL,
    referensi_pencairan VARCHAR(100)  NULL,
    tanggal_lunas       DATE          NULL,
    jenis_pelunasan     ENUM('NORMAL', 'DIPERCEPAT') NULL,
    created_at          DATETIME      NOT NULL,
    INDEX idx_pinjaman_anggota (anggota_id),
    INDEX idx_pinjaman_status (status),
    FOREIGN KEY (anggota_id) REFERENCES anggota (id),
    FOREIGN KEY (disetujui_oleh) REFERENCES pengguna (id)
);

CREATE TABLE jadwal_angsuran (
    id                  INT AUTO_INCREMENT PRIMARY KEY,
    pinjaman_id         INT    NOT NULL,
    angsuran_ke         INT    NOT NULL,
    tanggal_jatuh_tempo DATE   NOT NULL,
    pokok               BIGINT NOT NULL CHECK (pokok >= 0),
    jasa                BIGINT NOT NULL CHECK (jasa >= 0),
    pokok_terbayar      BIGINT NOT NULL DEFAULT 0 CHECK (pokok_terbayar >= 0),
    jasa_terbayar       BIGINT NOT NULL DEFAULT 0 CHECK (jasa_terbayar >= 0),
    denda_terbayar      BIGINT NOT NULL DEFAULT 0 CHECK (denda_terbayar >= 0),
    jasa_dibebaskan     BIGINT NOT NULL DEFAULT 0 CHECK (jasa_dibebaskan >= 0),
    tanggal_lunas       DATE   NULL,
    status              ENUM('BELUM_BAYAR', 'SEBAGIAN', 'LUNAS', 'LUNAS_DIPERCEPAT') NOT NULL DEFAULT 'BELUM_BAYAR',
    UNIQUE KEY uq_jadwal_pinjaman_ke (pinjaman_id, angsuran_ke),
    INDEX idx_jadwal_jatuh_tempo (tanggal_jatuh_tempo),
    FOREIGN KEY (pinjaman_id) REFERENCES pinjaman (id)
);

CREATE TABLE pembayaran (
    id              INT AUTO_INCREMENT PRIMARY KEY,
    no_bukti        VARCHAR(30)  NULL UNIQUE,
    idempotency_key VARCHAR(64)  NULL UNIQUE,
    pinjaman_id     INT          NOT NULL,
    jenis           ENUM('ANGSURAN', 'PELUNASAN_DIPERCEPAT') NOT NULL DEFAULT 'ANGSURAN',
    tanggal_bayar   DATE         NOT NULL,
    jumlah_bayar    BIGINT       NOT NULL CHECK (jumlah_bayar > 0),
    metode          VARCHAR(50)  NOT NULL DEFAULT 'Tunai',
    keterangan      VARCHAR(255) NOT NULL DEFAULT '',
    status          ENUM('VALID', 'BATAL') NOT NULL DEFAULT 'VALID',
    alasan_batal    VARCHAR(255) NULL,
    created_at      DATETIME     NOT NULL,
    INDEX idx_pembayaran_pinjaman (pinjaman_id),
    INDEX idx_pembayaran_tanggal (tanggal_bayar),
    FOREIGN KEY (pinjaman_id) REFERENCES pinjaman (id)
);

CREATE TABLE pembayaran_alokasi (
    id                 INT AUTO_INCREMENT PRIMARY KEY,
    pembayaran_id      INT    NOT NULL,
    jadwal_angsuran_id INT    NULL,
    komponen           ENUM('DENDA', 'JASA', 'POKOK', 'BIAYA_ADMIN') NOT NULL,
    jumlah             BIGINT NOT NULL CHECK (jumlah > 0),
    hari_terlambat     INT    NOT NULL DEFAULT 0,
    INDEX idx_alokasi_pembayaran (pembayaran_id),
    INDEX idx_alokasi_jadwal (jadwal_angsuran_id),
    FOREIGN KEY (pembayaran_id) REFERENCES pembayaran (id),
    FOREIGN KEY (jadwal_angsuran_id) REFERENCES jadwal_angsuran (id)
);
