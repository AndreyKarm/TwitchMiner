'use strict';

const form = document.getElementById('signin');
const input = document.getElementById('password');
const error = document.getElementById('signin-error');
const submit = document.getElementById('signin-submit');

function showError(text) {
	error.textContent = text;
	error.hidden = !text;
}

form.addEventListener('submit', async (e) => {
	e.preventDefault();
	if (!input.value) {
		showError('Enter the dashboard password.');
		input.focus();
		return;
	}
	submit.disabled = true;
	submit.textContent = 'Signing in...';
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
		showError(data.error || 'Signing in failed.');
		input.select();
	} catch {
		showError('Can\'t reach TwitchMiner. Is it still running?');
	} finally {
		submit.disabled = false;
		submit.textContent = 'Sign in';
	}
});
