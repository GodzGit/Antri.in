CREATE TABLE antrean_harian (
    layanan_id BIGINT NOT NULL REFERENCES layanan(id) ON DELETE CASCADE,
    tanggal DATE NOT NULL,
    nomor_terakhir INT DEFAULT 0 NOT NULL,
    PRIMARY KEY (layanan_id, tanggal)
);