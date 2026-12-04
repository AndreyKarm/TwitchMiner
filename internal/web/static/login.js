'use strict';

const form = document.getElementById('signin');
const input = document.getElementById('password');
const error = document.getElementById('signin-error');
const submit = document.getElementById('signin-submit');

// The page has no settings yet, so it uses the language last seen on the
// dashboard, or the browser's.
setLanguage(savedLanguage());

function showError(text) {
	error.textContent = text;
	error.hidden = !text;
}

form.addEventListener('submit', async (e) => {
	e.preventDefault();
	if (!input.value) {
		showError(t('signin.enter_password'));
		input.focus();
		return;
	}
	submit.disabled = true;
	submit.textContent = t('signin.signing_in');
	showError('');
	try {
		const res = await fetch('/api/login', {
			method: 'POST',
			headers: { 'Content-Type': 'application/json', 'X-Requested-With': 'TwitchMiner' },
			body: JSON.stringify({ password: input.value }),
		});
		if (res.ok) {
			location.replace('/');
			return;
		}
		const data = await res.json().catch(() => ({}));
		showError(data.error || t('signin.failed'));
		input.select();
	} catch {
		showError(t('signin.unreachable'));
	} finally {
		submit.disabled = false;
		submit.textContent = t('signin.submit');
	}
});
