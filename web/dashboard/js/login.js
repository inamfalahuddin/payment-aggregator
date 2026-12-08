// Login form: posts the credentials, then opens the dashboard on success.
const form = document.getElementById('login-form');
const errorEl = document.getElementById('login-error');
const submitBtn = form.querySelector('button[type="submit"]');

form.addEventListener('submit', async (event) => {
  event.preventDefault();
  errorEl.textContent = '';
  submitBtn.disabled = true;
  try {
    const res = await fetch('/dashboard/login', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        username: form.username.value,
        password: form.password.value,
      }),
    });
    if (res.ok) {
      location.replace('/dashboard/');
      return;
    }
    const body = await res.json().catch(() => ({}));
    errorEl.textContent = body.error || `Gagal masuk (HTTP ${res.status}).`;
    form.password.value = '';
    form.password.focus();
  } catch {
    errorEl.textContent = 'Tidak bisa menghubungi server.';
  } finally {
    submitBtn.disabled = false;
  }
});
