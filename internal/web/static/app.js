'use strict';

// ---------- helpers ----------

const $ = (sel) => document.querySelector(sel);

// h builds DOM nodes. Strings become text nodes, so server data is never
// parsed as HTML.
function h(tag, props, ...children) {
	const el = document.createElement(tag);
	for (const [key, value] of Object.entries(props || {})) {
		if (value === null || value === undefined || value === false) continue;
		if (key === 'class') el.className = value;
		else if (key === 'style') Object.assign(el.style, value);
		else if (key.startsWith('on')) el.addEventListener(key.slice(2), value);
		else if (value === true) el.setAttribute(key, '');
		else el.setAttribute(key, value);
	}
	for (const child of children.flat()) {
		if (child === null || child === undefined || child === false) continue;
		el.append(child instanceof Node ? child : document.createTextNode(String(child)));
	}
	return el;
}

const safeURL = (url) => (typeof url === 'string' && url.startsWith('https://') ? url : null);

// art sizes a Twitch CDN image URL and returns a CSS background value.
function art(url, w, hgt) {
	const safe = safeURL(url);
	if (!safe) return null;
	const sized = safe
		.replace('{width}', w * 2)
		.replace('{height}', hgt * 2)
		.replace(/-\d+x\d+(\.(?:jpg|png|jpeg))$/i, `-${w * 2}x${hgt * 2}$1`);
	return `url(${JSON.stringify(sized)})`;
}

function thumb(url, cls = 'thumb', w = 44, hgt = 60) {
	const bg = art(url, w, hgt);
	return h('span', { class: cls, style: bg ? { backgroundImage: bg } : null, 'aria-hidden': 'true' });
}

function fmtNumber(n) {
	return new Intl.NumberFormat(i18n.lang).format(n);
}

function fmtClock(seconds) {
	seconds = Math.max(0, Math.round(seconds));
	const hrs = Math.floor(seconds / 3600);
	const mins = Math.floor((seconds % 3600) / 60);
	const secs = seconds % 60;
	const pad = (v) => String(v).padStart(2, '0');
	return hrs > 0 ? `${hrs}:${pad(mins)}:${pad(secs)}` : `${mins}:${pad(secs)}`;
}

function fmtSpan(ms) {
	const mins = Math.round(Math.abs(ms) / 60000);
	if (mins < 60) return t('time.m', { m: mins });
	const hrs = Math.floor(mins / 60);
	if (hrs < 48) return t('time.hm', { h: hrs, m: mins % 60 });
	return t('time.dh', { d: Math.floor(hrs / 24), h: hrs % 24 });
}

const fmtMinutes = (mins) => fmtSpan(mins * 60000);

const fmtTime = (d) => d.toLocaleTimeString(i18n.lang, { hour: '2-digit', minute: '2-digit' });

// fmtAt names a coming moment: the time if it's today, with the weekday
// within a week, otherwise with the date.
function fmtAt(ms) {
	const d = new Date(ms);
	const now = new Date();
	const time = fmtTime(d);
	if (d.toDateString() === now.toDateString()) return time;
	if (ms - now.getTime() < 6 * 86400000) return `${d.toLocaleDateString(i18n.lang, { weekday: 'short' })} ${time}`;
	return `${d.toLocaleDateString(i18n.lang, { month: 'short', day: 'numeric' })} ${time}`;
}

function relative(iso) {
	const diff = new Date(iso).getTime() - Date.now();
	return t(diff >= 0 ? 'time.in' : 'time.ago', { span: fmtSpan(diff) });
}

// emptyState explains an empty panel: what's missing, why, and optionally a
// button that fixes it.
function emptyState(title, text, action) {
	return h('div', { class: 'empty' },
		h('p', { class: 'empty-title' }, title),
		text ? h('p', { class: 'empty-text' }, text) : null,
		action ? h('button', { type: 'button', class: 'btn-ghost small-btn', onclick: action.run }, action.label) : null,
	);
}

const openGames = { get label() { return t('progress.add_games'); }, run: () => showTab('games') };
const noGamesListed = () => state.settings && !state.settings.games_to_watch.length;

function toast(message, isError = false) {
	const el = h('div', { class: isError ? 'toast error' : 'toast', role: isError ? 'alert' : 'status' }, message);
	$('#toasts').append(el);
	setTimeout(() => el.remove(), isError ? 6000 : 3500);
}

async function api(path, body) {
	const res = await fetch(path, {
		method: 'POST',
		headers: { 'Content-Type': 'application/json', 'X-Requested-With': 'TwitchMiner' },
		body: JSON.stringify(body ?? {}),
	});
	const data = await res.json().catch(() => ({}));
	if (res.status === 401) signIn();
	if (!res.ok) throw Object.assign(new Error(data.error || res.statusText), { data });
	return data;
}

// signIn goes to the sign-in page, for when the dashboard's password is set
// or changed while this page is open.
function signIn() {
	location.replace('/login');
}

const storage = {
	get(key, fallback) {
		try {
			const v = localStorage.getItem(key);
			return v === null ? fallback : JSON.parse(v);
		} catch {
			return fallback;
		}
	},
	set(key, value) {
		try {
			localStorage.setItem(key, JSON.stringify(value));
		} catch {
			/* storage unavailable; filters just won't persist */
		}
	},
};

// ---------- state ----------

const state = {
	status: 'Starting...',
	login: null,
	settings: null,
	channels: [],
	inventory: [],
	progress: null,
	wanted: [],
	manual: { active: false },
	games: [],
	pubsub: null,
	version: '',
	update: null,
	history: { recent: [], total: 0 },
	schedule: null,
};

const invFilter = Object.assign({ status: 'all', link: 'all', search: '' }, storage.get('inventory-filter', {}));

// ---------- tabs ----------

const TABS = ['main', 'games', 'inventory', 'history', 'stats', 'settings'];
let activeTab = TABS.includes(location.hash.slice(1)) ? location.hash.slice(1) : 'main';

function showTab(name, focus = false) {
	activeTab = name;
	for (const btn of document.querySelectorAll('.tab')) {
		const on = btn.dataset.tab === name;
		btn.setAttribute('aria-selected', String(on));
		btn.tabIndex = on ? 0 : -1;
		if (on && focus) btn.focus();
		// On a phone the tab row scrolls sideways; keep the current tab in it.
		if (on && btn.offsetParent) btn.scrollIntoView({ block: 'nearest', inline: 'nearest' });
	}
	renderVisibility();
	history.replaceState(null, '', name === 'main' ? location.pathname : `#${name}`);
}

$('#tabs').addEventListener('click', (e) => {
	const btn = e.target.closest('.tab');
	if (btn) showTab(btn.dataset.tab);
});

$('#tabs').addEventListener('keydown', (e) => {
	if (e.key !== 'ArrowRight' && e.key !== 'ArrowLeft') return;
	const i = TABS.indexOf(activeTab) + (e.key === 'ArrowRight' ? 1 : -1);
	showTab(TABS[(i + TABS.length) % TABS.length], true);
});

const loggedIn = () => state.login?.state === 'logged_in';

function renderVisibility() {
	const ok = loggedIn();
	$('#login-view').hidden = ok;
	$('#tabs').hidden = !ok;
	for (const name of TABS) $(`#tab-${name}`).hidden = !ok || activeTab !== name;
	statsVisible(ok && activeTab === 'stats');
}

// ---------- status bar ----------

const modeLabel = (mode) => ({
	starting: t('mode.starting'),
	login: t('mode.login'),
	paused: t('mode.paused'),
	offhours: t('mode.offhours'),
	mining: t('mode.mining'),
	idle: t('mode.idle'),
})[mode];

const offHours = () => state.schedule?.enabled && !state.schedule.allowed;

// renderStatus shows what the miner is doing as a coloured badge, plus the
// status text when it adds something to the badge.
function renderStatus() {
	let mode = 'idle';
	if (state.login?.state === 'code') mode = 'login';
	else if (!loggedIn()) mode = 'starting';
	else if (state.paused) mode = 'paused';
	else if (offHours()) mode = 'offhours';
	else if (state.progress?.channel) mode = 'mining';
	const label = modeLabel(mode);
	$('#statusbar').dataset.mode = mode;
	$('#mode-label').textContent = label;
	let text = state.status || '';
	if (text === 'Starting...') text = t('status.starting');
	if (mode === 'offhours' && state.schedule.next) text = t('status.offhours', { time: fmtAt(new Date(state.schedule.next).getTime()) });
	// Hide status text that only repeats the badge, such as "Paused". The
	// server's text is English when the language follows the browser.
	const plain = text.replace(/\.+$/, '').toLowerCase();
	const repeats = [label, i18n.fallback[`mode.${mode}`] || ''].some((l) => l.toLowerCase() === plain);
	$('#status').textContent = repeats ? '' : text;
}

function renderManual() {
	const m = state.manual || {};
	$('#manual').hidden = !m.active;
	$('#manual-text').textContent = !m.active ? ''
		: m.channel ? t('status.manual_on', { game: m.game, channel: m.channel }) : t('status.manual', { game: m.game });
}

$('#manual-exit').addEventListener('click', () => api('/api/manual/exit').catch((err) => toast(err.message, true)));

function renderPubsub() {
	const p = state.pubsub;
	$('#pubsub').textContent = p && p.total ? `PubSub ${p.connected}/${p.total}` : '';
}

let connected = null;

function setConnection(ok) {
	connected = ok;
	const el = $('#conn');
	el.classList.toggle('ok', ok);
	el.classList.toggle('down', !ok);
	$('#conn-text').textContent = ok ? t('status.live') : t('status.reconnecting');
}

// ---------- login ----------

function renderLogin() {
	const l = state.login || { state: 'checking' };
	const card = $('#login-card');
	const account = $('#account');
	account.hidden = !loggedIn();
	account.textContent = l.login || '';
	account.title = l.login ? t('login.logged_in_as', { login: l.login }) : '';
	$('#account-detail').textContent = l.login ? t('login.account_detail', { login: l.login, id: l.user_id }) : '';

	if (l.state === 'code') {
		const link = safeURL(l.verification_uri) || 'https://www.twitch.tv/activate';
		card.replaceChildren(
			h('div', { class: 'card-header' },
				h('h1', null, t('login.connect_title')),
				h('p', null, t('login.connect_text')),
			),
			h('div', { class: 'device-code', 'aria-label': t('login.code') }, l.user_code),
			h('a', { class: 'btn', href: link, target: '_blank', rel: 'noopener noreferrer' }, t('login.open_activate')),
			h('p', { class: 'login-wait' }, h('span', { class: 'spinner', 'aria-hidden': 'true' }),
				h('span', { id: 'login-expiry' }, t('login.waiting'))),
		);
		tickLogin();
	} else if (l.state === 'error') {
		card.replaceChildren(
			h('div', { class: 'card-header' }, h('h1', null, t('login.title'))),
			h('p', { class: 'login-error' }, l.error || t('login.error')),
			h('p', { class: 'login-wait' }, h('span', { class: 'spinner', 'aria-hidden': 'true' }), t('login.retrying')),
		);
	} else {
		card.replaceChildren(
			h('div', { class: 'card-header' }, h('h1', null, t('login.title'))),
			h('p', { class: 'login-wait' }, h('span', { class: 'spinner', 'aria-hidden': 'true' }), t('login.checking')),
		);
	}
	renderVisibility();
	renderPaused();
}

function tickLogin() {
	const el = document.getElementById('login-expiry');
	const l = state.login;
	if (!el || !l || l.state !== 'code' || !l.expires_at) return;
	const left = (new Date(l.expires_at).getTime() - Date.now()) / 1000;
	el.textContent = left > 0 ? t('login.expires', { time: fmtClock(left) }) : t('login.new_code');
}

// ---------- now mining ----------

function progressRemaining(p) {
	const elapsed = Math.min(Math.max((Date.now() - p.updated_at) / 1000, 0), 59);
	return Math.max(p.remaining_minutes * 60 - elapsed, 0);
}

function renderProgress() {
	const root = $('#progress');
	const p = state.progress;
	if (!p) {
		if (state.paused) {
			root.replaceChildren(emptyState(t('progress.paused_title'), t('progress.paused_text')));
		} else if (offHours()) {
			const text = state.schedule.next
				? t('progress.offhours_text_at', { time: fmtAt(new Date(state.schedule.next).getTime()) })
				: t('progress.offhours_text');
			root.replaceChildren(emptyState(t('progress.offhours_title'), text,
				{ label: t('progress.hours_button'), run: () => showTab('settings') }));
		} else if (noGamesListed()) {
			root.replaceChildren(emptyState(t('progress.nothing_title'), t('progress.nothing_text'), openGames));
		} else {
			root.replaceChildren(emptyState(t('progress.idle_title'), t('progress.idle_text')));
		}
		return;
	}
	const pct = Math.round(p.progress * 100);
	const bg = art(p.benefit_image, 72, 72) || art(p.game_icon, 72, 96);
	const campaignURL = safeURL(p.campaign_url);
	// Finish times assume the channel stays live and keeps counting.
	const dropLeft = progressRemaining(p);
	const campaignLeft = Math.max(p.campaign_remaining_minutes * 60 - (p.remaining_minutes * 60 - dropLeft), dropLeft);
	const eta = [t('progress.drop_eta', { time: fmtAt(Date.now() + dropLeft * 1000) })];
	if (campaignLeft - dropLeft >= 60) {
		eta.push(t('progress.campaign_eta', { time: fmtAt(Date.now() + campaignLeft * 1000), left: fmtMinutes(campaignLeft / 60) }));
	}
	root.replaceChildren(
		h('div', { class: 'progress-card' },
			h('span', { class: 'progress-art', style: bg ? { backgroundImage: bg } : null, 'aria-hidden': 'true' }),
			h('div', { class: 'progress-body' },
				h('div', { class: 'progress-title' }, p.rewards || p.drop_name),
				h('div', { class: 'progress-sub' },
					campaignURL ? h('a', { href: campaignURL, target: '_blank', rel: 'noopener noreferrer' }, p.campaign_name) : p.campaign_name,
					` · ${p.game_name}`,
					p.channel ? ` · ${t('progress.on_channel', { channel: p.channel })}` : '',
				),
				h('div', { class: 'bar', role: 'progressbar', 'aria-valuemin': '0', 'aria-valuemax': '100', 'aria-valuenow': String(pct), 'aria-label': t('progress.bar_label') },
					h('span', { class: 'bar-fill', style: { width: `${pct}%` } })),
				h('div', { class: 'progress-stats' },
					h('span', null, h('strong', null, t('progress.minutes', { current: p.current_minutes, required: p.required_minutes }))),
					h('span', null, h('strong', { class: 'countdown', id: 'countdown' }, fmtClock(dropLeft)), ' ', t('progress.left_suffix')),
				),
				h('p', { class: 'progress-eta', title: t('progress.eta_title') }, eta.join(' · ')),
				p.wont_finish
					? h('p', { class: 'progress-eta warn' }, t('progress.wont_finish', { needed: fmtMinutes(p.remaining_minutes), left: fmtMinutes(p.minutes_left) }))
					: null,
			),
		),
	);
}

function tickProgress() {
	const el = document.getElementById('countdown');
	if (el && state.progress) el.textContent = fmtClock(progressRemaining(state.progress));
}

// ---------- mining queue ----------

function renderWanted() {
	const root = $('#wanted');
	const list = state.wanted || [];
	const total = list.reduce((sum, g) => sum + g.remaining_minutes, 0);
	$('#wanted-count').textContent = list.length
		? t('common.games', { n: list.length }) + (total ? ` · ${t('queue.to_watch', { time: fmtMinutes(total) })}` : '')
		: '';
	if (!list.length) {
		root.replaceChildren(noGamesListed() && state.settings.priority_list_only
			? emptyState(t('queue.empty_list_title'), t('queue.empty_list_text'), openGames)
			: emptyState(t('queue.empty_title'), t('queue.empty_text')));
		return;
	}
	const current = state.progress?.game_name;
	// Each game's finish time assumes the ones before it are mined first,
	// without breaks.
	let done = Date.now();
	root.replaceChildren(
		h('ol', { class: 'queue' },
			list.map((g, i) => {
				const all = g.campaigns.flatMap((c) => c.drops);
				const drops = all.map((d) => d.benefits.join(', ') || d.name);
				const shown = drops.slice(0, 3).join(' · ') + (drops.length > 3 ? ` · ${t('queue.more', { n: drops.length - 3 })}` : '');
				const late = all.filter((d) => d.wont_finish).map((d) => d.benefits.join(', ') || d.name);
				done += g.remaining_minutes * 60000;
				return h('li', { class: g.game_name === current ? 'queue-item current' : 'queue-item' },
					h('span', { class: 'queue-rank' }, i + 1),
					thumb(g.game_icon),
					h('div', { class: 'queue-body' },
						h('div', { class: 'queue-name' }, g.game_name, ' ',
							g.game_name === current ? h('span', { class: 'tag tag-pink' }, t('queue.mining')) : null, ' ',
							g.fallback ? h('span', { class: 'tag' }, t('queue.fallback')) : null, ' ',
							late.length
								? h('span', { class: 'tag tag-warn', title: `${t('queue.late_title')}\n${late.join('\n')}` },
									t('queue.wont_finish', { n: late.length }))
								: null),
						h('div', { class: 'queue-meta', title: drops.join('\n') }, shown),
					),
					g.remaining_minutes
						? h('div', { class: 'queue-eta', title: t('queue.eta_title') },
							h('span', null, fmtMinutes(g.remaining_minutes)),
							h('span', { class: 'muted' }, `~${fmtAt(done)}`))
						: null,
				);
			}),
		),
	);
}

// ---------- console ----------

function consoleLine(line) {
	const at = new Date(line.time);
	return h('div', { class: 'console-line' },
		h('time', { datetime: at.toISOString() }, at.toLocaleTimeString(i18n.lang)),
		line.text);
}

function appendConsole(lines, reset = false) {
	const root = $('#console');
	const stick = reset || root.scrollHeight - root.scrollTop - root.clientHeight < 40;
	if (reset) root.replaceChildren();
	root.append(...lines.map(consoleLine));
	while (root.childElementCount > 300) root.firstElementChild.remove();
	if (stick) root.scrollTop = root.scrollHeight;
}

// ---------- channels ----------

function renderChannels() {
	const root = $('#channels');
	const list = state.channels || [];
	const online = list.filter((c) => c.online).length;
	$('#channels-count').textContent = list.length ? t('channels.count', { online, total: list.length }) : '';
	if (!list.length) {
		root.replaceChildren(emptyState(t('channels.empty_title'), t('channels.empty_text')));
		return;
	}
	const groups = new Map();
	for (const c of list) {
		const key = c.online ? c.game_id || 'unknown' : 'offline';
		if (!groups.has(key)) groups.set(key, { name: c.online ? c.game || t('channels.unknown_game') : t('channels.offline_group'), icon: c.online ? c.game_icon : null, items: [] });
		groups.get(key).items.push(c);
	}
	const ordered = [...groups.entries()].sort(([a], [b]) => (a === 'offline') - (b === 'offline'));
	const scroll = root.scrollTop;
	root.replaceChildren(
		...ordered.map(([, g]) => {
			const viewers = g.items.reduce((sum, c) => sum + Math.max(c.viewers, 0), 0);
			return h('section', { class: 'channel-group' },
				h('div', { class: 'channel-group-head' },
					g.icon ? thumb(g.icon, 'thumb', 30, 40) : null,
					h('div', null,
						h('div', { class: 'channel-group-name' }, g.name),
						h('div', { class: 'channel-group-meta' },
							t('common.channels', { n: g.items.length }),
							viewers ? ` · ${t('common.viewers', { n: viewers })}` : ''),
					),
				),
				h('div', { class: 'channel-rows' }, g.items.map(channelRow)),
			);
		}),
	);
	root.scrollTop = scroll;
}

function channelRow(c) {
	const cls = ['channel'];
	if (c.watching) cls.push('watching');
	if (c.watchable) cls.push('watchable');
	if (!c.online || c.banned) cls.push('offline');
	let meta;
	if (c.watching) meta = h('span', { class: 'channel-meta live' }, t('channels.watching'));
	else if (c.online) meta = h('span', { class: 'channel-meta' }, t('common.viewers', { n: Math.max(c.viewers, 0) }));
	else meta = h('span', { class: 'channel-meta' }, c.pending ? t('channels.checking') : t('channels.offline'));
	let title = c.watchable ? t('channels.watch', { channel: c.name }) : t('channels.cant_progress');
	if (c.banned) title = banText(c);
	return h('div', { class: cls.join(' ') },
		h('button', {
			class: 'channel-pick',
			type: 'button',
			title,
			onclick: () => pickChannel(c),
		},
			h('span', { class: 'channel-name' }, c.name),
			c.banned ? h('span', { class: 'tag tag-red' }, c.banned_until ? t('channels.timed_out') : t('channels.banned')) : null,
			c.acl_based ? h('span', { class: 'tag tag-pink', title: t('channels.campaign_title') }, t('channels.campaign')) : null,
			c.online && c.drops_enabled && !c.banned ? h('span', { class: 'tag tag-green' }, t('channels.drops')) : null,
			meta,
		),
		h('a', { class: 'channel-open', href: safeURL(c.url), target: '_blank', rel: 'noopener noreferrer', title: t('channels.open', { channel: c.name }), 'aria-label': t('channels.open', { channel: c.name }) }, '↗'),
	);
}

function banText(c) {
	return c.banned_until
		? t('channels.timed_out_text', { channel: c.name, time: fmtAt(new Date(c.banned_until).getTime()) })
		: t('channels.banned_text', { channel: c.name });
}

async function pickChannel(c) {
	if (c.watching) return;
	if (c.banned) {
		toast(banText(c));
		return;
	}
	if (!c.watchable) {
		toast(t('channels.cant_progress_toast', { channel: c.name }));
		return;
	}
	try {
		await api('/api/channels/select', { id: c.id });
		toast(t('channels.switching', { channel: c.name }));
	} catch (err) {
		toast(err.message, true);
	}
}

// ---------- inventory ----------

function campaignMatches(c) {
	switch (invFilter.status) {
		case 'active': if (!c.active) return false; break;
		case 'upcoming': if (!c.upcoming) return false; break;
		case 'mining': if (c.mining_finished || c.expired) return false; break;
		case 'finished': if (!c.finished) return false; break;
	}
	if (invFilter.link === 'linked' && !c.linked) return false;
	if (invFilter.link === 'not_linked' && c.linked) return false;
	const q = invFilter.search.trim().toLowerCase();
	return !q || c.game_name.toLowerCase().includes(q) || c.name.toLowerCase().includes(q);
}

function renderInventory() {
	const list = (state.inventory || []).filter(campaignMatches);
	$('#inv-count').textContent = t('inventory.count', { shown: list.length, total: (state.inventory || []).length });
	for (const chip of document.querySelectorAll('#inv-status .chip')) {
		chip.setAttribute('aria-pressed', String(chip.dataset.status === invFilter.status));
	}
	$('#inv-link').value = invFilter.link;
	if (document.activeElement !== $('#inv-search')) $('#inv-search').value = invFilter.search;

	const root = $('#inventory');
	if (!list.length) {
		root.replaceChildren(state.inventory.length
			? emptyState(t('inventory.no_match_title'), t('inventory.no_match_text'))
			: emptyState(t('inventory.empty_title'), t('inventory.empty_text')));
		return;
	}
	root.replaceChildren(...list.map(campaignCard));
}

function campaignCard(c) {
	const url = safeURL(c.url);
	const linkURL = safeURL(c.link_url);
	const tags = [];
	if (c.active) tags.push(h('span', { class: 'tag tag-green' }, t('inventory.active')));
	else if (c.upcoming) tags.push(h('span', { class: 'tag' }, t('inventory.upcoming')));
	else tags.push(h('span', { class: 'tag tag-red' }, t('inventory.expired')));
	if (c.discovered) {
		tags.push(h('span', { class: 'tag tag-pink', title: t('inventory.found_title') }, t('inventory.found')));
	}
	if (c.linked) tags.push(h('span', { class: 'tag' }, t('inventory.linked')));
	else if (linkURL) tags.push(h('a', { href: linkURL, target: '_blank', rel: 'noopener noreferrer', class: 'tag tag-red', title: t('inventory.link_title') }, t('inventory.not_linked_link')));
	else tags.push(h('span', { class: 'tag tag-red' }, t('inventory.not_linked')));
	tags.push(h('span', { class: c.finished ? 'tag tag-green' : 'tag' }, t('inventory.claimed', { n: c.claimed_drops, total: c.total_drops })));

	return h('article', { class: c.mining_finished && !c.finished ? 'panel campaign dim' : 'panel campaign' },
		h('div', { class: 'campaign-head' },
			thumb(c.game_icon, 'thumb', 48, 64),
			h('div', null,
				url ? h('a', { class: 'campaign-title', href: url, target: '_blank', rel: 'noopener noreferrer' }, c.name) : h('span', { class: 'campaign-title' }, c.name),
				h('div', { class: 'campaign-game' }, c.game_name,
					c.remaining_minutes ? ` · ${t('inventory.watching_left', { time: fmtMinutes(c.remaining_minutes) })}` : ''),
				h('div', { class: 'campaign-tags' }, tags),
			),
		),
		h('div', { class: 'campaign-dates' },
			h('span', { class: 'muted' }, t(c.upcoming ? 'inventory.starts' : 'inventory.started', { when: relative(c.starts_at) })),
			h('span', { class: 'muted' }, t(c.expired ? 'inventory.ended' : 'inventory.ends', { when: relative(c.ends_at) })),
		),
		h('ul', { class: 'drops' }, c.drops.map(dropRow)),
	);
}

function dropRow(d) {
	const img = d.benefits.find((b) => safeURL(b.image_url));
	const bg = img ? art(img.image_url, 40, 40) : null;
	let stateText;
	let stateCls = 'drop-state';
	const lateText = d.wont_finish
		? t('inventory.late', { needed: fmtMinutes(d.needed_minutes), left: fmtMinutes(d.minutes_left) })
		: null;
	const minutes = { current: d.current_minutes, required: d.required_minutes };
	if (d.is_claimed) {
		stateText = t('inventory.drop_claimed');
		stateCls += ' claimed';
	} else if (d.is_ignored && d.ignored_reason === 'too_late') {
		stateText = t('inventory.drop_too_late');
		stateCls += ' warn';
	} else if (d.is_ignored) {
		stateText = d.ignored_reason === 'keyword' ? t('inventory.drop_keyword', { word: d.ignored_detail }) : t('inventory.drop_ignored');
	} else if (d.is_skipped) {
		stateText = t('inventory.drop_skipped');
	} else if (d.wont_finish) {
		stateText = t('inventory.drop_late', minutes);
		stateCls += ' warn';
	} else {
		stateText = t('inventory.drop_minutes', minutes);
	}
	const names = d.benefits.map((b) => b.name).join(', ') || d.name;
	return h('li', { class: 'drop' },
		h('span', { class: 'drop-img', style: bg ? { backgroundImage: bg } : null, 'aria-hidden': 'true' }),
		h('div', { class: 'drop-body' },
			h('div', { class: 'drop-line' },
				h('span', { class: 'drop-name', title: `${d.name}\n${names}` }, names),
				h('span', { class: stateCls, title: lateText }, stateText)),
			h('div', { class: d.is_claimed ? 'bar thin done' : 'bar thin' },
				h('span', { class: 'bar-fill', style: { width: `${Math.round(d.progress * 100)}%` } })),
		),
	);
}

$('#inv-status').addEventListener('click', (e) => {
	const chip = e.target.closest('.chip');
	if (!chip) return;
	invFilter.status = chip.dataset.status;
	storage.set('inventory-filter', invFilter);
	renderInventory();
});

$('#inv-link').addEventListener('change', (e) => {
	invFilter.link = e.target.value;
	storage.set('inventory-filter', invFilter);
	renderInventory();
});

$('#inv-search').addEventListener('input', (e) => {
	invFilter.search = e.target.value;
	storage.set('inventory-filter', invFilter);
	renderInventory();
});

// ---------- history ----------

// fmtDay names a past moment: the time today, "Yesterday" and the time, or
// the date and time.
function fmtDay(ms) {
	const d = new Date(ms);
	const now = new Date();
	const time = fmtTime(d);
	if (d.toDateString() === now.toDateString()) return t('time.today_at', { time });
	const yesterday = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1);
	if (d.toDateString() === yesterday.toDateString()) return t('time.yesterday_at', { time });
	const opts = { month: 'short', day: 'numeric' };
	if (d.getFullYear() !== now.getFullYear()) opts.year = 'numeric';
	return `${d.toLocaleDateString(i18n.lang, opts)} ${time}`;
}

function renderHistory() {
	const recent = state.history?.recent || [];
	const total = state.history?.total || 0;
	const root = $('#history');
	$('#history-csv').hidden = total === 0;
	$('#history-hint').textContent = total > recent.length
		? t('history.hint_more', { shown: recent.length, total })
		: t('history.hint');
	if (!recent.length) {
		root.replaceChildren(h('li', null, emptyState(t('history.empty_title'), t('history.empty_text'))));
		return;
	}
	root.replaceChildren(...recent.map((r) => {
		const bg = art(r.icon, 40, 40);
		return h('li', { class: 'history-row' },
			h('span', { class: 'drop-img', style: bg ? { backgroundImage: bg } : null, 'aria-hidden': 'true' }),
			h('div', { class: 'history-body' },
				h('span', { class: 'history-reward', title: r.drop }, r.rewards || r.drop),
				h('span', { class: 'history-meta' }, [r.game, r.campaign, r.channel ? t('history.on_channel', { channel: r.channel }) : null].filter(Boolean).join(' · '))),
			h('time', { class: 'history-time', datetime: r.time, title: new Date(r.time).toLocaleString(i18n.lang) }, fmtDay(new Date(r.time).getTime())),
		);
	}));
}

// ---------- stats ----------

const stats = { days: storage.get('stats-days', 7), data: null, loading: false, shown: false };

// fmtWatch shows a watch time in hours and minutes; long totals in hours.
function fmtWatch(seconds) {
	const mins = Math.round(seconds / 60);
	if (mins < 60) return t('time.m', { m: mins });
	const hrs = Math.floor(mins / 60);
	return hrs >= 100 ? t('time.h', { h: hrs }) : t('time.hm', { h: hrs, m: mins % 60 });
}

// dayDate turns a "2006-01-02" day into a local Date at midnight.
const dayDate = (day) => {
	const [y, m, d] = day.split('-').map(Number);
	return new Date(y, m - 1, d);
};

const fmtShortDay = (day) => dayDate(day).toLocaleDateString(i18n.lang, { month: 'short', day: 'numeric' });

function gameIcon(name) {
	const key = name.toLowerCase();
	const c = (state.inventory || []).find((c) => c.game_name?.toLowerCase() === key && safeURL(c.game_icon));
	return c?.game_icon || savedIcon(name);
}

async function loadStats() {
	if (stats.loading) return;
	stats.loading = true;
	try {
		const res = await fetch(`/api/stats?days=${stats.days}`, { headers: { 'X-Requested-With': 'TwitchMiner' } });
		if (res.status === 401) return signIn();
		if (!res.ok) throw new Error(res.statusText);
		stats.data = await res.json();
		renderStats();
	} catch (err) {
		if (!stats.data) toast(t('stats.load_failed', { error: err.message }), true);
	} finally {
		stats.loading = false;
	}
}

// statsVisible reloads the stats when the tab comes into view.
function statsVisible(visible) {
	if (visible && !stats.shown) loadStats();
	stats.shown = visible;
}

setInterval(() => {
	if (stats.shown && !document.hidden) loadStats();
}, 60000);

$('#stats-range').addEventListener('click', (e) => {
	const chip = e.target.closest('.chip');
	if (!chip) return;
	stats.days = Number(chip.dataset.days);
	storage.set('stats-days', stats.days);
	renderStatsRange();
	loadStats();
});

function renderStatsRange() {
	for (const chip of document.querySelectorAll('#stats-range .chip')) {
		chip.setAttribute('aria-pressed', String(Number(chip.dataset.days) === stats.days));
	}
}

function renderStats() {
	renderStatsRange();
	const v = stats.data;
	if (!v) return;
	const tile = (value, label) => h('div', { class: 'stat-tile' },
		h('span', { class: 'stat-value' }, value),
		h('span', { class: 'stat-label' }, label));
	$('#stats-summary').replaceChildren(
		tile(fmtWatch(v.seconds), t('stats.watched')),
		tile(fmtNumber(v.drops), t('stats.drops_claimed', { n: v.drops })),
		tile(fmtNumber(v.games.length), t('stats.games', { n: v.games.length })),
		tile(fmtNumber(v.channels.length), t('stats.channels', { n: v.channels.length })),
	);
	renderStatsChart(v.days || []);

	$('#stats-games-count').textContent = v.games.length ? t('common.games', { n: v.games.length }) : '';
	const topGame = Math.max(1, ...v.games.map((g) => g.seconds));
	$('#stats-games').replaceChildren(...(v.games.length
		? v.games.map((g) => statsRow(
			thumb(gameIcon(g.game), 'thumb thumb-sm', 30, 40),
			h('span', { class: 'stats-name', title: g.game }, g.game),
			g.drops ? t('common.drops', { n: g.drops }) : null,
			g.seconds, topGame))
		: [h('li', null, emptyState(t('stats.empty_games_title'), t('stats.empty_games_text')))]));

	$('#stats-channels-count').textContent = v.channels.length ? t('common.channels', { n: v.channels.length }) : '';
	const topChannel = Math.max(1, ...v.channels.map((c) => c.seconds));
	$('#stats-channels').replaceChildren(...(v.channels.length
		? v.channels.map((c) => statsRow(
			null,
			h('a', { class: 'stats-name', href: `https://www.twitch.tv/${encodeURIComponent(c.channel)}`, target: '_blank', rel: 'noopener noreferrer', title: c.channel }, c.name || c.channel),
			(c.games || []).join(', ') || null,
			c.seconds, topChannel))
		: [h('li', null, emptyState(t('stats.empty_games_title'), t('stats.empty_channels_text')))]));
}

function statsRow(icon, name, meta, seconds, top) {
	return h('li', { class: icon ? 'stats-row' : 'stats-row no-icon' },
		icon,
		h('div', { class: 'stats-body' },
			h('div', { class: 'stats-line' }, name, h('span', { class: 'stats-time' }, fmtWatch(seconds))),
			meta ? h('span', { class: 'stats-meta', title: meta }, meta) : null,
			h('span', { class: 'stats-bar', 'aria-hidden': 'true' },
				h('span', { style: { width: `${Math.max(1, (seconds / top) * 100).toFixed(1)}%` } }))),
	);
}

const SVG_NS = 'http://www.w3.org/2000/svg';
function svg(tag, attrs, ...children) {
	const el = document.createElementNS(SVG_NS, tag);
	for (const [k, val] of Object.entries(attrs || {})) el.setAttribute(k, val);
	for (const child of children) if (child) el.append(child);
	return el;
}

// renderStatsChart draws one bar per day. Each bar's tooltip has the day,
// the time watched and the drops claimed.
function renderStatsChart(days) {
	const root = $('#stats-days');
	if (!days.length || days.every((d) => !d.seconds)) {
		root.replaceChildren(emptyState(t('stats.chart_empty_title'), t('stats.chart_empty_text')));
		return;
	}
	const top = Math.max(...days.map((d) => d.seconds));
	const width = days.length * 10;
	const height = 100;
	const gap = days.length > 60 ? 0 : 2;
	const today = new Date().toDateString();
	const bars = days.map((d, i) => {
		const hgt = d.seconds ? Math.max(1, (d.seconds / top) * height) : 0;
		const tip = `${dayDate(d.day).toLocaleDateString(i18n.lang, { weekday: 'short', month: 'short', day: 'numeric', year: 'numeric' })}: ${fmtWatch(d.seconds)}${d.drops ? `, ${t('common.drops', { n: d.drops })}` : ''}`;
		return svg('g', { class: dayDate(d.day).toDateString() === today ? 'bar today' : 'bar' },
			svg('title', null, document.createTextNode(tip)),
			svg('rect', { class: 'bar-hit', x: i * 10, y: 0, width: 10, height }),
			hgt ? svg('rect', { class: 'bar-fill', x: i * 10 + gap / 2, y: height - hgt, width: 10 - gap, height: hgt }) : null);
	});
	const chart = svg('svg', { viewBox: `0 0 ${width} ${height}`, preserveAspectRatio: 'none', role: 'img', 'aria-label': t('stats.chart_label', { time: fmtWatch(top) }) }, ...bars);
	const mid = days[Math.floor((days.length - 1) / 2)];
	root.replaceChildren(
		h('div', { class: 'chart-top' }, h('span', null, t('stats.max', { time: fmtWatch(top) }))),
		h('div', { class: 'chart-plot' }, chart),
		h('div', { class: 'chart-axis' },
			h('span', null, fmtShortDay(days[0].day)),
			days.length > 2 ? h('span', null, fmtShortDay(mid.day)) : null,
			h('span', null, fmtShortDay(days.at(-1).day))),
	);
}

// ---------- settings ----------

const benefits = () => [
	['BADGE', t('settings.benefit_badge')],
	['EMOTE', t('settings.benefit_emote')],
	['DIRECT_ENTITLEMENT', t('settings.benefit_item')],
	['UNKNOWN', t('settings.benefit_other')],
];

const alertEvents = () => [
	['campaign_started', t('settings.event_campaign_started'), t('settings.event_campaign_started_hint')],
	['drop_claimed', t('settings.event_drop_claimed'), t('settings.event_drop_claimed_hint')],
	['campaign_completed', t('settings.event_campaign_completed'), t('settings.event_campaign_completed_hint')],
	['login_required', t('settings.event_login_required'), t('settings.event_login_required_hint')],
	['update_needed', t('settings.event_update_needed'), t('settings.event_update_needed_hint')],
];

async function saveSettings(patch, message) {
	let saved = true;
	try {
		state.settings = await api('/api/settings', patch);
		if (message) toast(message);
	} catch (err) {
		saved = false;
		if (err.data?.settings) state.settings = err.data.settings;
		toast(err.message, true);
	}
	// After a refused save, fields still being edited keep what was typed.
	renderSettings(saved);
	renderGamesTab();
}

// renderSettings refreshes the form. Text fields being edited are left
// alone unless force is set (after the user saves).
function renderSettings(force = false) {
	const s = state.settings;
	if (!s) return;

	$('#allow-unlinked').checked = s.allow_unlinked_campaigns;
	$('#skip-late').checked = s.skip_unfinishable_drops;

	$('#benefits').replaceChildren(
		...benefits().map(([key, label]) =>
			h('label', { class: 'check' },
				h('input', {
					type: 'checkbox',
					checked: s.mining_benefits[key] !== false,
					onchange: (e) => saveSettings({ mining_benefits: { [key]: e.target.checked } }),
				}),
				label)),
	);

	const setField = (sel, value) => {
		const el = $(sel);
		if (force || (document.activeElement !== el && !el.dataset.dirty)) {
			el.value = value;
			delete el.dataset.dirty;
		}
	};
	setField('#blacklist', s.drop_name_blacklist.join('\n'));
	setField('#preferred', (s.preferred_channels ?? []).join('\n'));
	setField('#preferred-check', s.preferred_check_minutes);
	setField('#blocked', (s.blocked_channels ?? []).join('\n'));
	setField('#refresh', s.minimum_refresh_interval_minutes);
	setField('#campaign-check', s.campaign_check_minutes);
	setField('#hide-expired', s.hide_expired_after_hours);
	setField('#quality', s.connection_quality);
	setField('#proxy', s.proxy);
	setField('#telegram-chat', s.telegram_chat_id);
	setField('#hours-start', s.mining_hours_start);
	setField('#hours-end', s.mining_hours_end);
	$('#hours-enabled').checked = s.mining_hours_enabled;
	$('#check-updates').checked = s.check_updates !== false;
	renderPassword();
	renderLanguage();

	$('#alert-events').replaceChildren(
		...alertEvents().map(([key, label, detail]) =>
			h('label', { class: 'check' },
				h('input', {
					type: 'checkbox',
					checked: s.alert_events?.[key] !== false,
					onchange: (e) => saveSettings({ alert_events: { [key]: e.target.checked } }),
				}),
				h('span', { class: 'check-text' }, label, h('small', null, detail)))),
	);
	const connected = s.telegram_configured || s.discord_configured || s.webhook_configured;
	const hint = $('#alerts-hint');
	hint.textContent = connected ? t('settings.alerts_connected') : t('settings.alerts_none');
	hint.classList.toggle('warn', !connected);

	// The server never sends secrets back; it only says whether they're set.
	const alertState = (id, on) => {
		const tag = $(id);
		tag.textContent = on ? t('common.on') : t('common.off');
		tag.className = on ? 'tag tag-green' : 'tag';
	};
	alertState('#telegram-state', s.telegram_configured);
	alertState('#discord-state', s.discord_configured);
	// Blank fields keep the saved secret, so say so without taking much room.
	$('#telegram-token').placeholder = s.telegram_token_set ? t('settings.saved_hidden') : '123456789:ABC-DEF...';
	$('#discord-webhook').placeholder = s.discord_configured ? t('settings.saved_hidden_url') : 'https://discord.com/api/webhooks/...';
	renderTelegramChats();
	$('#telegram-test').disabled = !s.telegram_configured;
	$('#telegram-clear').disabled = !s.telegram_token_set && !s.telegram_chat_id;
	$('#discord-test').disabled = !s.discord_configured;
	$('#discord-clear').disabled = !s.discord_configured;
	alertState('#webhook-state', s.webhook_configured);
	$('#webhook-url').placeholder = s.webhook_configured ? t('settings.saved_hidden_url') : 'https://...';
	setField('#webhook-format', s.webhook_format || 'json');
	$('#webhook-test').disabled = !s.webhook_configured;
	$('#webhook-clear').disabled = !s.webhook_configured;
}

for (const sel of ['#blacklist', '#preferred', '#preferred-check', '#blocked', '#refresh', '#campaign-check', '#quality', '#proxy', '#telegram-chat', '#hours-start', '#hours-end']) {
	$(sel).addEventListener('input', (e) => { e.target.dataset.dirty = '1'; });
}

// ---------- mining hours ----------

const validClock = (v) => /^([01]\d|2[0-3]):[0-5]\d$/.test(v);

function saveHours(enabled) {
	const start = $('#hours-start').value;
	const end = $('#hours-end').value;
	if (!validClock(start) || !validClock(end)) {
		$('#hours-enabled').checked = state.settings?.mining_hours_enabled;
		return toast(t('settings.hours_invalid'), true);
	}
	saveSettings({ mining_hours_enabled: enabled, mining_hours_start: start, mining_hours_end: end },
		enabled ? t('settings.hours_on', { start, end }) : t('settings.hours_off'));
}

$('#hours-enabled').addEventListener('change', (e) => saveHours(e.target.checked));
$('#hours-save').addEventListener('click', () => saveHours($('#hours-enabled').checked));

// ---------- dashboard password ----------

function renderPassword() {
	const s = state.settings;
	if (!s) return;
	const set = s.dashboard_password_set;
	const fixed = s.dashboard_password_fixed;
	const tag = $('#password-state');
	tag.textContent = set ? t('common.on') : t('common.off');
	tag.className = set ? 'tag tag-green' : 'tag';
	$('#password-hint').textContent = fixed
		? t('settings.password_fixed')
		: set ? t('settings.password_set') : t('settings.password_unset');
	$('#password-hint').classList.toggle('warn', !set);
	$('#password-field').hidden = fixed;
	$('#password-label').textContent = set ? t('settings.new_password') : t('settings.password');
	$('#password-save').hidden = fixed;
	$('#password-save').textContent = set ? t('settings.change_password') : t('settings.set_password');
	$('#password-clear').hidden = fixed || !set;
	$('#signout').hidden = !set;
}

$('#password-save').addEventListener('click', async () => {
	const input = $('#dashboard-password');
	if (input.value.length < 8) return toast(t('settings.password_short'), true);
	await saveSettings({ dashboard_password: input.value }, t('settings.password_saved'));
	input.value = '';
});

$('#password-clear').addEventListener('click', () =>
	confirmDialog(t('settings.password_remove_title'), t('settings.password_remove_text'), t('common.remove'), () =>
		saveSettings({ clear_dashboard_password: true }, t('settings.password_removed'))));

$('#signout').addEventListener('click', () =>
	api('/api/signout').then(signIn).catch((err) => toast(err.message, true)));

// ---------- campaign alerts ----------

$('#telegram-save').addEventListener('click', async () => {
	const token = $('#telegram-token');
	await saveSettings({ telegram_bot_token: token.value.trim(), telegram_chat_id: $('#telegram-chat').value.trim() }, t('settings.telegram_saved'));
	token.value = '';
});

$('#discord-save').addEventListener('click', async () => {
	const hook = $('#discord-webhook');
	await saveSettings({ discord_webhook_url: hook.value.trim() }, t('settings.discord_saved'));
	hook.value = '';
});

$('#telegram-clear').addEventListener('click', () => saveSettings({ clear_telegram: true }, t('settings.telegram_removed')));

$('#webhook-save').addEventListener('click', async () => {
	const hook = $('#webhook-url');
	await saveSettings({ webhook_url: hook.value.trim(), webhook_format: $('#webhook-format').value }, t('settings.webhook_saved'));
	hook.value = '';
});
$('#webhook-clear').addEventListener('click', () => saveSettings({ clear_webhook: true }, t('settings.webhook_removed')));

// renderTelegramChats helps find the chat ID: with a token saved and no
// chat yet, the miner answers messages to the bot with their chat ID and
// lists the chats here to pick from.
function renderTelegramChats() {
	const s = state.settings;
	const el = $('#telegram-chats');
	const waiting = !!s && s.telegram_token_set && !s.telegram_chat_id;
	el.hidden = !waiting;
	if (!waiting) return;
	const chats = state.telegram_chats || [];
	el.replaceChildren(
		h('p', { class: 'chat-finder-hint' }, chats.length ? t('settings.chats_pick') : t('settings.chats_waiting')),
		...chats.map((c) => h('div', { class: 'chat-row' },
			h('div', { class: 'chat-row-body' },
				h('span', { class: 'name' }, c.name || t('settings.chat_unnamed')),
				h('span', { class: 'muted small' }, `${c.type || t('settings.chat')} · ${c.id}`)),
			h('button', {
				type: 'button',
				class: 'btn-ghost small-btn',
				'aria-label': t('settings.chat_use', { chat: c.name || c.id }),
				onclick: () => saveSettings({ telegram_chat_id: c.id }, t('settings.chat_saved')),
			}, t('common.use')))),
	);
}
$('#discord-clear').addEventListener('click', () => saveSettings({ clear_discord: true }, t('settings.discord_removed')));

const alertTargetName = (target) => ({ telegram: 'Telegram', discord: 'Discord', webhook: t('settings.target_webhook') })[target];
for (const target of ['telegram', 'discord', 'webhook']) {
	$(`#${target}-test`).addEventListener('click', async (e) => {
		const btn = e.currentTarget;
		btn.disabled = true;
		try {
			await api('/api/alerts/test', { target });
			toast(t('settings.test_sent', { target: alertTargetName(target) }));
		} catch (err) {
			toast(err.message, true);
		} finally {
			btn.disabled = false;
		}
	});
}

// ---------- pause ----------

function renderPaused() {
	const btn = $('#pause');
	btn.hidden = !loggedIn();
	btn.textContent = state.paused ? t('status.resume') : t('status.pause');
	btn.classList.toggle('btn-paused', !!state.paused);
	$('#check-now').hidden = !loggedIn();
	renderChecks();
	renderStatus();
	renderProgress();
}

$('#pause').addEventListener('click', () =>
	api('/api/pause', { paused: !state.paused }).catch((err) => toast(err.message, true)));

// ---------- outdated Twitch requests ----------

const RELEASES_URL = 'https://github.com/AndreyKarm/TwitchMiner/releases';

// renderOutdated warns when Twitch stopped accepting requests the miner
// relies on, which only an update fixes.
function renderOutdated() {
	const ops = state.outdated || [];
	const el = $('#outdated');
	el.hidden = ops.length === 0;
	if (el.hidden) return;
	el.replaceChildren(
		h('strong', null, `${t('banner.outdated')} `),
		`${t('banner.outdated_text', { n: ops.length, requests: ops.join(', ') })} `,
		h('a', { href: RELEASES_URL, target: '_blank', rel: 'noopener noreferrer' }, t('banner.get_latest')),
	);
}

// ---------- new version ----------

// renderUpdate announces a newer release until it's dismissed in this
// browser; the next release shows again.
function renderUpdate() {
	const rel = state.update;
	const el = $('#update');
	el.hidden = !rel || state.settings?.check_updates === false || storage.get('dismissed-update', '') === rel.version;
	if (el.hidden) return;
	const url = /^https:\/\/github\.com\//.test(rel.url || '') ? rel.url : RELEASES_URL;
	el.replaceChildren(
		h('span', null,
			h('strong', null, `${t('banner.update', { version: rel.version })} `),
			`${t('banner.running', { version: state.version })} `,
			h('a', { href: url, target: '_blank', rel: 'noopener noreferrer' }, t('banner.whats_new'))),
		h('button', {
			type: 'button',
			class: 'btn-ghost small-btn',
			onclick: () => {
				storage.set('dismissed-update', rel.version);
				renderUpdate();
			},
		}, t('common.dismiss')),
	);
}

// ---------- campaign checks ----------

// renderChecks shows when campaigns were last loaded and when the next
// reload is due. It runs every second so the times stay current.
function renderChecks() {
	const el = $('#checks');
	const { last, next } = state.checks || {};
	if (!loggedIn() || (!last && !next)) {
		el.hidden = true;
		return;
	}
	const parts = [];
	if (last) {
		const ago = Date.now() - new Date(last).getTime();
		parts.push(ago < 60000 ? t('status.checked_now') : t('status.checked_ago', { span: fmtSpan(ago) }));
	}
	if (next) {
		const left = new Date(next).getTime() - Date.now();
		parts.push(left < 60000 ? (left > 0 ? t('status.next_soon') : t('status.next_due')) : t('status.next_in', { span: fmtSpan(left) }));
	}
	el.textContent = parts.join(' · ');
	el.title = next ? t('status.next_at', { time: new Date(next).toLocaleTimeString(i18n.lang) }) : '';
	el.hidden = false;
}

async function checkNow(e) {
	const btn = e.currentTarget;
	btn.disabled = true;
	try {
		await api('/api/reload');
		toast(state.paused ? t('settings.checking_resume') : t('settings.checking'));
	} catch (err) {
		toast(err.message, true);
	} finally {
		// A check takes a few seconds; don't queue a pile of them.
		setTimeout(() => { btn.disabled = false; }, 5000);
	}
}

$('#check-now').addEventListener('click', checkNow);

$('#allow-unlinked').addEventListener('change', (e) => saveSettings({ allow_unlinked_campaigns: e.target.checked }));
$('#skip-late').addEventListener('change', (e) => saveSettings({ skip_unfinishable_drops: e.target.checked }));
$('#check-updates').addEventListener('change', (e) =>
	saveSettings({ check_updates: e.target.checked }, e.target.checked ? t('settings.updates_on') : t('settings.updates_off')));

$('#blacklist-save').addEventListener('click', () => {
	const lines = $('#blacklist').value.split('\n');
	saveSettings({ drop_name_blacklist: lines }, t('settings.ignored_saved'));
});

$('#preferred-save').addEventListener('click', () => {
	const check = Number($('#preferred-check').value);
	if (!Number.isInteger(check) || check < 1 || check > 1440) {
		return toast(t('settings.preferred_invalid'), true);
	}
	saveSettings({
		preferred_channels: $('#preferred').value.split('\n'),
		preferred_check_minutes: check,
	}, t('settings.preferred_saved'));
});

$('#blocked-save').addEventListener('click', () =>
	saveSettings({ blocked_channels: $('#blocked').value.split('\n') }, t('settings.blocked_saved')));

$('#connection-save').addEventListener('click', () => {
	const refresh = Number($('#refresh').value);
	if (!Number.isInteger(refresh) || refresh < 5 || refresh > 1440) {
		return toast(t('settings.refresh_invalid'), true);
	}
	const check = Number($('#campaign-check').value);
	if (!Number.isInteger(check) || check < 1 || check > 1440) {
		return toast(t('settings.check_invalid'), true);
	}
	const hideExpired = Number($('#hide-expired').value);
	if (!Number.isInteger(hideExpired) || hideExpired < 0 || hideExpired > 2160) {
		return toast(t('settings.expired_invalid'), true);
	}
	saveSettings({
		minimum_refresh_interval_minutes: refresh,
		campaign_check_minutes: check,
		hide_expired_after_hours: hideExpired,
		connection_quality: Number($('#quality').value),
		proxy: $('#proxy').value.trim(),
	}, t('settings.connection_saved'));
});

$('#reload').addEventListener('click', checkNow);

$('#logout').addEventListener('click', () =>
	confirmDialog(t('settings.logout_title'), t('settings.logout_text'), t('page.log_out'), () =>
		api('/api/logout').then(() => toast(t('settings.logged_out'))).catch((err) => toast(err.message, true))));

// ---------- language ----------

function renderLanguage() {
	const select = $('#language');
	const current = state.settings?.language || '';
	select.replaceChildren(
		h('option', { value: '' }, t('language.auto')),
		...LANGUAGES.map(([code, name]) => h('option', { value: code, lang: code }, name)),
	);
	select.value = current;
}

$('#language').addEventListener('change', async (e) => {
	const wanted = e.target.value;
	await saveSettings({ language: wanted });
	if ((state.settings?.language || '') !== wanted) return;
	await followLanguage();
	toast(t('settings.language_saved'));
});

// followLanguage switches the page to the language in the settings and
// redraws everything in it.
async function followLanguage() {
	const setting = state.settings?.language || '';
	if (setting === i18n.setting) return;
	if (await setLanguage(setting)) renderAll();
}

function renderAll() {
	applyI18n(document);
	if (connected !== null) setConnection(connected);
	for (const render of Object.values(renderers)) render();
	renderStats();
}

// confirmDialog uses the shared modal styles from app.css.
function confirmDialog(title, text, action, onConfirm) {
	const previous = document.activeElement;
	const close = () => {
		overlay.remove();
		document.removeEventListener('keydown', onKey);
		previous?.focus?.();
	};
	const onKey = (e) => { if (e.key === 'Escape') close(); };
	const confirmBtn = h('button', { type: 'button', class: 'btn-danger', onclick: () => { close(); onConfirm(); } }, action);
	const overlay = h('div', { class: 'modal-overlay', onclick: (e) => { if (e.target === overlay) close(); } },
		h('div', { class: 'modal-content', role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': 'dialog-title' },
			h('h2', { id: 'dialog-title' }, title),
			h('p', null, text),
			h('div', { class: 'modal-actions' },
				h('button', { type: 'button', class: 'btn-ghost', onclick: close }, t('common.cancel')),
				confirmBtn),
		),
	);
	document.addEventListener('keydown', onKey);
	document.body.append(overlay);
	confirmBtn.focus();
}

// ---------- games tab ----------

const sameName = (a, b) => a.toLowerCase() === b.toLowerCase();
const listedGames = () => state.settings?.games_to_watch || [];
const isListed = (name) => listedGames().some((g) => sameName(g, name));

// gameCatalog summarizes every game with a campaign, most useful first:
// games with drops left to mine, then active ones, then by the earliest end.
function gameCatalog() {
	const byName = new Map();
	const entry = (name, icon) => {
		const key = name.toLowerCase();
		if (!byName.has(key)) {
			byName.set(key, { name, icon: null, active: 0, upcoming: 0, linked: false, starts: Infinity, ends: Infinity, toMine: 0, rewards: [] });
		}
		const g = byName.get(key);
		if (!g.icon && safeURL(icon)) g.icon = icon;
		return g;
	};
	for (const c of state.inventory || []) {
		if (c.expired) continue;
		const g = entry(c.game_name, c.game_icon);
		if (c.active) g.active++;
		if (c.upcoming) {
			g.upcoming++;
			g.starts = Math.min(g.starts, Date.parse(c.starts_at));
		}
		g.linked ||= c.linked;
		g.ends = Math.min(g.ends, Date.parse(c.ends_at));
		for (const d of c.drops) {
			if (d.is_claimed || !d.is_mineable) continue;
			g.toMine++;
			for (const b of d.benefits) {
				if (g.rewards.length < 3 && !g.rewards.includes(b.name)) g.rewards.push(b.name);
			}
		}
	}
	for (const name of state.games || []) entry(name);
	return [...byName.values()].sort((a, b) =>
		(b.toMine > 0) - (a.toMine > 0) || (b.active > 0) - (a.active > 0) || a.ends - b.ends || a.name.localeCompare(b.name));
}

// savedIcon is the box art the miner looked up for a game, for games with no
// campaign to take a picture from.
const savedIcon = (name) => state.game_icons?.[name.toLowerCase()] || null;

function gameMeta(g) {
	if (!g || !(g.active || g.upcoming)) return t('games.no_campaign');
	const parts = [];
	if (g.active) parts.push(t('games.active_campaigns', { n: g.active }));
	else parts.push(t('games.starts', { when: relative(new Date(g.starts).toISOString()) }));
	parts.push(g.toMine ? t('games.to_mine', { n: g.toMine }) : t('games.nothing_left'));
	if (Number.isFinite(g.ends)) parts.push(t('games.ends', { when: relative(new Date(g.ends).toISOString()) }));
	return parts.join(' · ');
}

function addGame(name) {
	name = name.trim();
	if (!name || !state.settings) return;
	if (isListed(name)) return toast(t('games.already_listed', { game: name }));
	const known = gameCatalog().find((g) => sameName(g.name, name));
	if (known) name = known.name;
	setWatchList([...listedGames(), name], t('games.added', { game: name }));
}

function removeGame(name) {
	setWatchList(listedGames().filter((g) => g !== name), t('games.removed', { game: name }));
}

function moveGame(from, to) {
	const list = [...listedGames()];
	const [game] = list.splice(from, 1);
	list.splice(to, 0, game);
	setWatchList(list);
}

// setWatchList shows the new order right away, then saves it.
function setWatchList(list, message) {
	state.settings.games_to_watch = list;
	renderGamesTab();
	renderWanted();
	saveSettings({ games_to_watch: list }, message);
}

let drag = null;
let renderDeferred = false;

function renderGamesTab() {
	if (!state.settings) return;
	if (drag) {
		renderDeferred = true;
		return;
	}
	renderDeferred = false;
	const catalog = gameCatalog();
	const byName = new Map(catalog.map((g) => [g.name.toLowerCase(), g]));
	const list = listedGames();
	// Keep keyboard focus on the same handle when the list is redrawn.
	const focused = document.activeElement?.closest?.('#games .game-row')?.dataset.index;
	$('#priority-only').checked = state.settings.priority_list_only;
	$('#ending-soonest').checked = state.settings.priority_ending_soonest;
	$('#watch-hint').textContent = state.settings.priority_ending_soonest ? t('games.hint_soonest') : t('games.hint_order');
	$('#watch-count').textContent = list.length ? t('common.games', { n: list.length }) : '';
	$('#games').replaceChildren(
		...(list.length
			? list.map((name, i) => watchRow(name, i, list.length, byName.get(name.toLowerCase())))
			: [h('li', { class: 'empty' }, t('games.list_empty'))]),
	);
	if (focused !== undefined) $(`#games .game-row[data-index="${focused}"] .drag-handle`)?.focus();
	renderAvailable(catalog);
	if (combo.open) renderSuggestions();
}

function watchRow(name, i, total, g) {
	return h('li', { class: 'game-row', 'data-index': i, onpointerdown: (e) => startDrag(e, i) },
		h('button', {
			class: 'drag-handle',
			type: 'button',
			title: t('games.drag'),
			'aria-label': t('games.drag_label', { game: name, rank: i + 1, total }),
			onkeydown: (e) => keyMove(e, i),
		}, h('span', { class: 'grip', 'aria-hidden': 'true' })),
		h('span', { class: 'rank' }, i + 1),
		thumb(g?.icon || savedIcon(name), 'thumb thumb-sm', 30, 40),
		h('div', { class: 'game-row-body' },
			h('span', { class: 'name', title: name }, name),
			h('span', { class: g?.toMine ? 'game-row-meta' : 'game-row-meta dim' }, gameMeta(g))),
		h('button', { class: 'icon-btn remove', type: 'button', title: t('common.remove'), 'aria-label': t('games.remove', { game: name }), onclick: () => removeGame(name) }, '✕'),
	);
}

function keyMove(e, i) {
	const last = listedGames().length - 1;
	const to = { ArrowUp: i - 1, ArrowDown: i + 1, Home: 0, End: last }[e.key];
	if (to === undefined) return;
	e.preventDefault();
	if (to < 0 || to > last || to === i) return;
	moveGame(i, to);
	$(`#games .game-row[data-index="${to}"] .drag-handle`)?.focus();
}

// startDrag reorders with pointer events so mouse, pen and touch all work.
// Touch drags start only from the handle, so the list still scrolls.
function startDrag(e, from) {
	if (e.button !== 0 || e.target.closest('.icon-btn')) return;
	if (e.pointerType !== 'mouse' && !e.target.closest('.drag-handle')) return;
	const listEl = $('#games');
	const rows = [...listEl.querySelectorAll('.game-row')];
	if (rows.length < 2) return;
	e.preventDefault();
	const row = rows[from];
	const tops = rows.map((r) => r.getBoundingClientRect().top);
	const step = tops[1] - tops[0];
	const startY = e.clientY;
	drag = { to: from };
	row.setPointerCapture(e.pointerId);
	row.classList.add('dragging');
	listEl.classList.add('sorting');

	const move = (ev) => {
		const dy = Math.max(tops[0] - tops[from], Math.min(tops.at(-1) - tops[from], ev.clientY - startY));
		row.style.transform = `translateY(${dy}px)`;
		const to = Math.max(0, Math.min(rows.length - 1, from + Math.round(dy / step)));
		drag.to = to;
		rows.forEach((r, i) => {
			if (r === row) return;
			let shift = 0;
			if (from < to && i > from && i <= to) shift = -step;
			else if (from > to && i >= to && i < from) shift = step;
			r.style.transform = shift ? `translateY(${shift}px)` : '';
		});
	};
	const end = (ev) => {
		row.removeEventListener('pointermove', move);
		row.removeEventListener('pointerup', end);
		row.removeEventListener('pointercancel', end);
		const { to } = drag;
		drag = null;
		listEl.classList.remove('sorting');
		if (ev.type === 'pointerup' && to !== from) {
			moveGame(from, to);
			return;
		}
		row.classList.remove('dragging');
		rows.forEach((r) => { r.style.transform = ''; });
		if (renderDeferred) renderGamesTab();
	};
	row.addEventListener('pointermove', move);
	row.addEventListener('pointerup', end);
	row.addEventListener('pointercancel', end);
}

function renderAvailable(catalog) {
	const root = $('#available');
	if (!catalog.length) {
		root.replaceChildren(h('li', { class: 'empty' }, state.inventory.length ? t('games.none_open') : t('games.loading')));
		$('#games-add-all').disabled = true;
		return;
	}
	root.replaceChildren(...catalog.map((g) => {
		const listed = isListed(g.name);
		return h('li', { class: listed ? 'available-item listed' : 'available-item' },
			thumb(g.icon, 'thumb', 36, 48),
			h('div', { class: 'available-body' },
				h('div', { class: 'available-name' }, g.name, ' ',
					(g.active || g.upcoming) && !g.linked ? h('span', { class: 'tag tag-red', title: t('games.link_title') }, t('inventory.not_linked')) : null),
				h('div', { class: 'available-meta' }, gameMeta(g)),
				g.rewards.length ? h('div', { class: 'available-rewards', title: g.rewards.join('\n') }, g.rewards.join(' · ')) : null,
			),
			listed
				? h('span', { class: 'added' }, t('common.added'))
				: h('button', { type: 'button', class: 'btn-ghost small-btn', 'aria-label': t('games.add', { game: g.name }), onclick: () => addGame(g.name) }, t('common.add')),
		);
	}));
	$('#games-add-all').disabled = catalog.every((g) => isListed(g.name));
}

$('#games-add-all').addEventListener('click', () => {
	const extra = gameCatalog().map((g) => g.name).filter((name) => !isListed(name));
	if (extra.length) setWatchList([...listedGames(), ...extra], t('games.added_many', { n: extra.length }));
});

$('#priority-only').addEventListener('change', (e) => saveSettings({ priority_list_only: e.target.checked }));
$('#ending-soonest').addEventListener('change', (e) => saveSettings({ priority_ending_soonest: e.target.checked }));

// ---------- game search (combobox) ----------

// search holds Twitch's category matches for the query in `q`, so games
// without a known campaign can be suggested too.
const combo = { open: false, items: [], active: -1, search: { q: '', games: [] } };
const comboInput = $('#game-input');
const comboList = $('#game-suggestions');

// suggestionItems lists unlisted games matching the query, prefix matches
// first, then Twitch categories, plus an option to add exactly what was typed.
function suggestionItems() {
	const typed = comboInput.value.trim();
	const q = typed.toLowerCase();
	const catalog = gameCatalog();
	let matches = catalog.filter((g) => !isListed(g.name) && g.name.toLowerCase().includes(q));
	if (q) matches.sort((a, b) => b.name.toLowerCase().startsWith(q) - a.name.toLowerCase().startsWith(q));
	const items = matches.slice(0, 8).map((game) => ({ name: game.name, game }));
	const found = q && combo.search.q === q ? combo.search.games : [];
	for (const g of found) {
		if (items.length >= 8) break;
		if (isListed(g.name) || catalog.some((c) => sameName(c.name, g.name))) continue;
		items.push({ name: g.name, game: { name: g.name, icon: safeURL(g.icon) } });
	}
	const known = catalog.some((g) => sameName(g.name, typed)) || found.some((g) => sameName(g.name, typed));
	if (typed && !isListed(typed) && !known) items.push({ name: typed, custom: true });
	return items;
}

let searchTimer = 0;

// searchTwitch looks the query up among Twitch's categories after a short
// pause in typing, and redraws the list if the query is still current.
function searchTwitch() {
	clearTimeout(searchTimer);
	const q = comboInput.value.trim().toLowerCase();
	if (!q || combo.search.q === q) return;
	searchTimer = setTimeout(async () => {
		try {
			const res = await fetch(`/api/games/search?q=${encodeURIComponent(q)}`, { headers: { 'X-Requested-With': 'TwitchMiner' } });
			if (res.status === 401) signIn();
			if (!res.ok) return;
			const games = await res.json();
			combo.search = { q, games: Array.isArray(games) ? games : [] };
			if (combo.open && comboInput.value.trim().toLowerCase() === q) renderSuggestions();
		} catch {
			/* offline; the known games still show */
		}
	}, 250);
}

function renderSuggestions() {
	combo.items = suggestionItems();
	combo.active = Math.min(combo.active, combo.items.length - 1);
	if (!combo.items.length) {
		const typed = comboInput.value.trim();
		comboList.replaceChildren(h('li', { class: 'suggestion-empty', role: 'presentation' },
			typed ? t('games.already_listed', { game: typed }) : t('games.all_listed')));
	} else {
		comboList.replaceChildren(...combo.items.map((item, i) =>
			h('li', {
				id: `suggestion-${i}`,
				role: 'option',
				class: i === combo.active ? 'suggestion active' : 'suggestion',
				'aria-selected': String(i === combo.active),
				onpointerdown: (e) => {
					e.preventDefault();
					pickSuggestion(i);
				},
				onpointerenter: () => setActiveSuggestion(i),
			},
			item.custom ? h('span', { class: 'thumb thumb-sm suggestion-plus', 'aria-hidden': 'true' }, '+') : thumb(item.game.icon, 'thumb thumb-sm', 30, 40),
			h('div', { class: 'suggestion-body' },
				h('div', { class: 'suggestion-name' }, item.custom ? t('games.add_typed', { game: item.name }) : item.name),
				h('div', { class: 'suggestion-meta' }, item.custom ? t('games.add_typed_hint') : gameMeta(item.game))),
			)));
	}
	updateActiveDescendant();
}

function setActiveSuggestion(i) {
	combo.active = i;
	comboList.querySelectorAll('.suggestion').forEach((el, j) => {
		el.classList.toggle('active', j === i);
		el.setAttribute('aria-selected', String(j === i));
	});
	comboList.querySelector('.suggestion.active')?.scrollIntoView({ block: 'nearest' });
	updateActiveDescendant();
}

function updateActiveDescendant() {
	if (combo.active >= 0) comboInput.setAttribute('aria-activedescendant', `suggestion-${combo.active}`);
	else comboInput.removeAttribute('aria-activedescendant');
}

function openCombo() {
	if (combo.open) return;
	combo.open = true;
	comboList.hidden = false;
	comboInput.setAttribute('aria-expanded', 'true');
	renderSuggestions();
}

function closeCombo() {
	combo.open = false;
	combo.active = -1;
	comboList.hidden = true;
	comboInput.setAttribute('aria-expanded', 'false');
	updateActiveDescendant();
}

function pickSuggestion(i) {
	const item = combo.items[i];
	if (!item) return;
	addGame(item.name);
	comboInput.value = '';
	combo.active = -1;
	renderSuggestions();
}

comboInput.addEventListener('focus', openCombo);
comboInput.addEventListener('blur', closeCombo);
comboInput.addEventListener('input', () => {
	combo.active = comboInput.value.trim() ? 0 : -1;
	openCombo();
	renderSuggestions();
	searchTwitch();
});
comboInput.addEventListener('keydown', (e) => {
	switch (e.key) {
		case 'ArrowDown':
			e.preventDefault();
			openCombo();
			if (combo.items.length) setActiveSuggestion((combo.active + 1) % combo.items.length);
			break;
		case 'ArrowUp':
			e.preventDefault();
			openCombo();
			if (combo.items.length) setActiveSuggestion((combo.active - 1 + combo.items.length) % combo.items.length);
			break;
		case 'Enter':
			e.preventDefault();
			if (combo.open && combo.active >= 0) pickSuggestion(combo.active);
			else if (comboInput.value.trim()) {
				addGame(comboInput.value);
				comboInput.value = '';
				renderSuggestions();
			}
			break;
		case 'Escape':
			if (combo.open) closeCombo();
			else comboInput.value = '';
			break;
	}
});

// ---------- live updates ----------

const renderers = {
	status: renderStatus,
	login: renderLogin,
	settings: () => { followLanguage(); renderSettings(); renderGamesTab(); renderWanted(); renderProgress(); renderUpdate(); },
	channels: renderChannels,
	inventory: () => { renderInventory(); renderGamesTab(); },
	progress: () => { renderProgress(); renderWanted(); renderStatus(); },
	wanted: renderWanted,
	manual: renderManual,
	games: renderGamesTab,
	game_icons: renderGamesTab,
	paused: renderPaused,
	checks: renderChecks,
	outdated: renderOutdated,
	update: renderUpdate,
	telegram_chats: renderTelegramChats,
	pubsub: renderPubsub,
	version: () => { $('#version').textContent = `TwitchMiner ${state.version}`; },
	history: renderHistory,
	schedule: () => { renderStatus(); renderProgress(); },
};

// checkSession sends the browser to the sign-in page when the stream broke
// because the dashboard now wants a password.
async function checkSession() {
	try {
		const res = await fetch('/api/session');
		const s = await res.json();
		if (s.password && !s.signed_in) signIn();
	} catch {
		/* miner unreachable; EventSource keeps retrying */
	}
}

function connect() {
	const es = new EventSource('/api/events');
	es.onopen = () => setConnection(true);
	es.onerror = () => {
		setConnection(false);
		checkSession();
	};
	for (const [name, render] of Object.entries(renderers)) {
		es.addEventListener(name, (e) => {
			state[name] = JSON.parse(e.data);
			render();
		});
	}
	es.addEventListener('console', (e) => appendConsole([JSON.parse(e.data)]));
	es.addEventListener('console_history', (e) => appendConsole(JSON.parse(e.data), true));
}

setInterval(() => {
	tickProgress();
	tickLogin();
	renderChecks();
}, 1000);

// Start in the language last used here, so the first paint is already
// translated; the settings may switch it once they arrive.
setLanguage(savedLanguage()).finally(() => {
	showTab(activeTab);
	renderLogin();
	renderProgress();
	renderWanted();
	renderChannels();
	renderInventory();
	renderHistory();
	renderStatus();
	connect();
});
