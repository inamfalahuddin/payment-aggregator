---
description: Cek memory leak, latency, dan spike API + worker di stack sementara
argument-hint: "[spike | soak MENIT]"
---

Jalankan pengecekan performa project ini dan laporkan hasilnya.

1. Jalankan `test/perf/perf_check.sh $ARGUMENTS` dari root project (tanpa argumen = `spike`). Beri timeout 10 menit. Untuk `soak`, jalankan di background.
2. Script sudah mengurus semuanya: stack terisolasi, pemanasan, baseline, beban, jeda GC, dua snapshot pembanding, dan pembersihan. Jangan menguji stack development atau server lain sebagai gantinya.
3. Exit code: 0 = PASS/WARN, 1 = ada FAIL, 2 = pengecekan gagal berjalan (bukan hasil performa; laporkan errornya).
4. Laporkan tabel dari script apa adanya, lalu **Temuan Utama** dan **Rekomendasi Perbaikan**. Jangan tampilkan log atau profil mentah.

Cara menilai:

- Heap atau goroutine **FAIL** = naik di kedua siklus. Cari penyebabnya: ulangi dengan `KEEP=1`, lalu baca profil di `/tmp/perf-check/`, dan hapus folder run itu setelah selesai.
- **WARN** = naik lalu berhenti, biasanya pool atau buffer. Jangan sebut leak tanpa bukti dari `soak`.
- Latency bergantung pada mesin dan beban lain. Kalau hanya latency yang FAIL, ulangi sekali sebelum menyimpulkan.
- Jangan mengubah kode aplikasi dari command ini. Usulkan perbaikannya dan tunggu persetujuan.
