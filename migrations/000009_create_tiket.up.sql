CREATE TABLE tiket (
    id BIGSERIAL PRIMARY KEY,
    layanan_id BIGINT NOT NULL REFERENCES layanan(id) ON DELETE CASCADE,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    loket_id BIGINT REFERENCES loket(id) ON DELETE SET NULL,
    tanggal DATE NOT NULL,
    nomor INT NOT NULL,
    kode VARCHAR(20) NOT NULL,
    status VARCHAR(20) DEFAULT 'menunggu' NOT NULL CHECK (status IN ('menunggu', 'dipanggil', 'selesai', 'dilewati', 'batal')),
    diambil_at TIMESTAMPTZ DEFAULT NOW() NOT NULL,
    dipanggil_at TIMESTAMPTZ,
    selesai_at TIMESTAMPTZ,
    version INT DEFAULT 1 NOT NULL,
    UNIQUE (layanan_id, tanggal, nomor)
);

-- Partial Unique Index: 1 user hanya boleh punya 1 tiket aktif per layanan per hari
CREATE UNIQUE INDEX idx_tiket_aktif_per_user_layanan 
ON tiket (user_id, layanan_id, tanggal) 
WHERE status IN ('menunggu', 'dipanggil');