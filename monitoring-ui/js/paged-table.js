// paged-table.js — tabel + pagination + error = satu komponen.
//
// fetchPage({ page, pageSize, cursor }) mengembalikan salah satu bentuk:
//   offset: { items, total }        → pagination dengan nomor halaman
//   cursor: { items, next }         → next = cursor halaman berikutnya ("" bila habis)
import { renderTable, setMessage } from './ui.js';
import { renderPagination } from './pagination.js';

export function createPagedTable({
  table, pager, msg, columns, fetchPage,
  pageSize = 25, pageSizes = [10, 25, 50, 100], empty = 'Tidak ada data', rowId,
}) {
  const state = { page: 1, pageSize, total: null, hasNext: false };

  // cursors[i] = cursor untuk halaman i+1. cursors[0] selalu "" (halaman pertama).
  const cursors = [''];
  let seq = 0; // respons dari permintaan lama diabaikan

  const drawPager = () => renderPagination(pager, {
    page: state.page,
    pageSize: state.pageSize,
    total: state.total,
    hasNext: state.hasNext,
    pageSizes,
    onChange: ({ page, pageSize: size }) => {
      // Cursor hanya berlaku untuk ukuran halaman yang sama
      if (size !== state.pageSize) cursors.length = 1;
      state.page = page;
      state.pageSize = size;
      load();
    },
  });

  async function load() {
    const id = ++seq;
    setMessage(msg);
    try {
      const res = await fetchPage({
        page: state.page,
        pageSize: state.pageSize,
        cursor: cursors[state.page - 1] ?? '',
      });
      if (id !== seq) return;

      if (res.total === undefined) {
        // Mode cursor
        state.total = null;
        state.hasNext = Boolean(res.next);
        cursors[state.page] = res.next || '';
      } else {
        // Mode offset
        state.total = res.total;
        state.hasNext = false;
      }
      renderTable(table, columns, res.items ?? [], { empty, rowId });
      drawPager();
    } catch (err) {
      if (id !== seq) return;
      // Tabel lama tetap tampil; hanya pesan yang berubah
      setMessage(msg, err.message || 'Gagal memuat data');
    }
  }

  return {
    load,
    reload: load,
    reset() {
      state.page = 1;
      cursors.length = 1;
      return load();
    },
  };
}
