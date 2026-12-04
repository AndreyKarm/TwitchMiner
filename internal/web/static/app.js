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
	return new Intl.NumberFormat().format(n);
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
	if (mins < 60) return `${mins}m`;
	const hrs = Math.floor(mins / 60);
	if (hrs < 48) return `${hrs}h ${mins % 60}m`;
	return `${Math.floor(hrs / 24)}d ${hrs % 24}h`;
}

const fmtMinutes = (mins) => fmtSpan(mins * 60000);

// fmtAt names a coming moment: the time if it's today, with the weekday
// within a week, otherwise with the date.
function fmtAt(ms) {
	const d = new Date(ms);
	const now = new Date();
	const time = d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
	if (d.toDateString() === now.toDateString()) return time;
	if (ms - now.getTime() < 6 * 86400000) return `${d.toLocaleDateString([], { weekday: 'short' })} ${time}`;
	return `${d.toLocaleDateString([], { month: 'short', day: 'numeric' })} ${time}`;
}

function relative(iso) {
	const diff = new Date(iso).getTime() - Date.now();
	return diff >= 0 ? `in ${fmtSpan(diff)}` : `${fmtSpan(diff)} ago`;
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

const openGames = { label: 'Add games', run: () => showTab('games') };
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

const MODE_LABELS = { starting: 'Starting', login: 'Login needed', paused: 'Paused', offhours: 'Off hours', mining: 'Mining', idle: 'Idle' };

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
	const label = MODE_LABELS[mode];
	$('#statusbar').dataset.mode = mode;
	$('#mode-label').textContent = label;
	let text = state.status || '';
	if (mode === 'offhours' && state.schedule.next) text = `Outside mining hours · resumes at ${fmtAt(new Date(state.schedule.next).getTime())}`;
	$('#status').textContent = text.replace(/\.+$/, '').toLowerCase() === label.toLowerCase() ? '' : text;
}

function renderManual() {
	const m = state.manual || {};
	$('#manual').hidden = !m.active;
	$('#manual-text').textContent = m.active ? `Manual mode: ${m.game}${m.channel ? ` on ${m.channel}` : ''}` : '';
}

$('#manual-exit').addEventListener('click', () => api('/api/manual/exit').catch((err) => toast(err.message, true)));

function renderPubsub() {
	const p = state.pubsub;
	$('#pubsub').textContent = p && p.total ? `PubSub ${p.connected}/${p.total}` : '';
}

function setConnection(ok) {
	const el = $('#conn');
	el.classList.toggle('ok', ok);
	el.classList.toggle('down', !ok);
	$('#conn-text').textContent = ok ? 'Live' : 'Reconnecting';
}

// ---------- login ----------

function renderLogin() {
	const l = state.login || { state: 'checking' };
	const card = $('#login-card');
	const account = $('#account');
	account.hidden = !loggedIn();
	account.textContent = l.login || '';
	account.title = l.login ? `Logged in as ${l.login}` : '';
	$('#account-detail').textContent = l.login ? `Logged in as ${l.login} (user ID ${l.user_id}).` : '';

	if (l.state === 'code') {
		const link = safeURL(l.verification_uri) || 'https://www.twitch.tv/activate';
		card.replaceChildren(
			h('div', { class: 'card-header' },
				h('h1', null, 'Connect your Twitch account'),
				h('p', null, 'Open the Twitch activation page and enter this code. TwitchMiner continues automatically once you approve it.'),
			),
			h('div', { class: 'device-code', 'aria-label': 'Activation code' }, l.user_code),
			h('a', { class: 'btn', href: link, target: '_blank', rel: 'noopener noreferrer' }, 'Open twitch.tv/activate'),
			h('p', { class: 'login-wait' }, h('span', { class: 'spinner', 'aria-hidden': 'true' }),
				h('span', { id: 'login-expiry' }, 'Waiting for approval')),
		);
		tickLogin();
	} else if (l.state === 'error') {
		card.replaceChildren(
			h('div', { class: 'card-header' }, h('h1', null, 'Twitch login')),
			h('p', { class: 'login-error' }, l.error || 'Something went wrong.'),
			h('p', { class: 'login-wait' }, h('span', { class: 'spinner', 'aria-hidden': 'true' }), 'Retrying shortly...'),
		);
	} else {
		card.replaceChildren(
			h('div', { class: 'card-header' }, h('h1', null, 'Twitch login')),
			h('p', { class: 'login-wait' }, h('span', { class: 'spinner', 'aria-hidden': 'true' }), 'Checking your saved login...'),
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
	el.textContent = left > 0 ? `Waiting for approval · code expires in ${fmtClock(left)}` : 'Getting a new code...';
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
			root.replaceChildren(emptyState('Mining is paused', 'Resume mining to pick a channel again. Finished drops are still claimed.'));
		} else if (offHours()) {
			const next = state.schedule.next ? ` at ${fmtAt(new Date(state.schedule.next).getTime())}` : '';
			root.replaceChildren(emptyState('Outside mining hours', `Mining starts again${next}. Finished drops are still claimed. Change the hours in Settings.`,
				{ label: 'Mining hours', run: () => showTab('settings') }));
		} else if (noGamesListed()) {
			root.replaceChildren(emptyState('Nothing to mine yet', 'Add the games you want drops for, and TwitchMiner finds a channel to watch.', openGames));
		} else {
			root.replaceChildren(emptyState('Nothing is being mined right now', 'None of your games has a campaign you can earn. TwitchMiner keeps checking for new ones.'));
		}
		return;
	}
	const pct = Math.round(p.progress * 100);
	const bg = art(p.benefit_image, 72, 72) || art(p.game_icon, 72, 96);
	const campaignURL = safeURL(p.campaign_url);
	// Finish times assume the channel stays live and keeps counting.
	const dropLeft = progressRemaining(p);
	const campaignLeft = Math.max(p.campaign_remaining_minutes * 60 - (p.remaining_minutes * 60 - dropLeft), dropLeft);
	const eta = [`Drop done around ${fmtAt(Date.now() + dropLeft * 1000)}`];
	if (campaignLeft - dropLeft >= 60) {
		eta.push(`campaign around ${fmtAt(Date.now() + campaignLeft * 1000)} (${fmtMinutes(campaignLeft / 60)} left)`);
	}
	root.replaceChildren(
		h('div', { class: 'progress-card' },
			h('span', { class: 'progress-art', style: bg ? { backgroundImage: bg } : null, 'aria-hidden': 'true' }),
			h('div', { class: 'progress-body' },
				h('div', { class: 'progress-title' }, p.rewards || p.drop_name),
				h('div', { class: 'progress-sub' },
					campaignURL ? h('a', { href: campaignURL, target: '_blank', rel: 'noopener noreferrer' }, p.campaign_name) : p.campaign_name,
					` · ${p.game_name}`,
					p.channel ? ` · on ${p.channel}` : '',
				),
				h('div', { class: 'bar', role: 'progressbar', 'aria-valuemin': '0', 'aria-valuemax': '100', 'aria-valuenow': String(pct), 'aria-label': 'Drop progress' },
					h('span', { class: 'bar-fill', style: { width: `${pct}%` } })),
				h('div', { class: 'progress-stats' },
					h('span', null, h('strong', null, `${p.current_minutes} / ${p.required_minutes}`), ' minutes'),
					h('span', null, h('strong', { class: 'countdown', id: 'countdown' }, fmtClock(dropLeft)), ' left'),
				),
				h('p', { class: 'progress-eta', title: 'If the channel stays live and Twitch keeps counting' }, eta.join(' · ')),
				p.wont_finish
					? h('p', { class: 'progress-eta warn' }, `Won't finish in time: it needs ${fmtMinutes(p.remaining_minutes)} more, but ends in ${fmtMinutes(p.minutes_left)}.`)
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
		? `${list.length} game${list.length === 1 ? '' : 's'}${total ? ` · ${fmtMinutes(total)} to watch` : ''}`
		: '';
	if (!list.length) {
		root.replaceChildren(noGamesListed() && state.settings.priority_list_only
			? emptyState('Your watch list is empty', 'Games you add are mined in this order.', openGames)
			: emptyState('The queue is empty', 'No campaign for your games has rewards left to mine.'));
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
				const shown = drops.slice(0, 3).join(' · ') + (drops.length > 3 ? ` · +${drops.length - 3} more` : '');
				const late = all.filter((d) => d.wont_finish).map((d) => d.benefits.join(', ') || d.name);
				done += g.remaining_minutes * 60000;
				return h('li', { class: g.game_name === current ? 'queue-item current' : 'queue-item' },
					h('span', { class: 'queue-rank' }, i + 1),
					thumb(g.game_icon),
					h('div', { class: 'queue-body' },
						h('div', { class: 'queue-name' }, g.game_name, ' ',
							g.game_name === current ? h('span', { class: 'tag tag-pink' }, 'mining') : null, ' ',
							g.fallback ? h('span', { class: 'tag' }, 'fallback') : null, ' ',
							late.length
								? h('span', { class: 'tag tag-warn', title: `Needs more watching than the time left:\n${late.join('\n')}` },
									late.length === 1 ? 'won\'t finish' : `${late.length} won't finish`)
								: null),
						h('div', { class: 'queue-meta', title: drops.join('\n') }, shown),
					),
					g.remaining_minutes
						? h('div', { class: 'queue-eta', title: 'Watching left, and when it\'s done if the games above are mined first without breaks' },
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
	const t = new Date(line.time);
	return h('div', { class: 'console-line' },
		h('time', { datetime: t.toISOString() }, t.toLocaleTimeString()),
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
	$('#channels-count').textContent = list.length ? `${online} live of ${list.length}` : '';
	if (!list.length) {
		root.replaceChildren(emptyState('No channels yet', 'Live channels appear here once a game on your list has a campaign to mine.'));
		return;
	}
	const groups = new Map();
	for (const c of list) {
		const key = c.online ? c.game_id || 'unknown' : 'offline';
		if (!groups.has(key)) groups.set(key, { name: c.online ? c.game || 'Unknown game' : 'Offline', icon: c.online ? c.game_icon : null, items: [] });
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
							`${g.items.length} channel${g.items.length === 1 ? '' : 's'}`,
							viewers ? ` · ${fmtNumber(viewers)} viewers` : ''),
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
	if (c.watching) meta = h('span', { class: 'channel-meta live' }, 'Watching');
	else if (c.online) meta = h('span', { class: 'channel-meta' }, `${fmtNumber(c.viewers)} viewers`);
	else meta = h('span', { class: 'channel-meta' }, c.pending ? 'Checking...' : 'Offline');
	let title = c.watchable ? `Watch ${c.name}` : 'This channel can\'t progress a wanted drop right now';
	if (c.banned) title = banText(c);
	return h('div', { class: cls.join(' ') },
		h('button', {
			class: 'channel-pick',
			type: 'button',
			title,
			onclick: () => pickChannel(c),
		},
			h('span', { class: 'channel-name' }, c.name),
			c.banned ? h('span', { class: 'tag tag-red' }, c.banned_until ? 'timed out' : 'banned') : null,
			c.acl_based ? h('span', { class: 'tag tag-pink', title: 'Listed by the campaign' }, 'campaign') : null,
			c.online && c.drops_enabled && !c.banned ? h('span', { class: 'tag tag-green' }, 'drops') : null,
			meta,
		),
		h('a', { class: 'channel-open', href: safeURL(c.url), target: '_blank', rel: 'noopener noreferrer', title: `Open ${c.name} on Twitch`, 'aria-label': `Open ${c.name} on Twitch` }, '↗'),
	);
}

function banText(c) {
	return c.banned_until
		? `You're timed out in ${c.name}'s chat until ${fmtAt(new Date(c.banned_until).getTime())}, so it can't earn drops until then.`
		: `You're banned from ${c.name}'s chat, so it can't earn drops.`;
}

async function pickChannel(c) {
	if (c.watching) return;
	if (c.banned) {
		toast(banText(c));
		return;
	}
	if (!c.watchable) {
		toast(`${c.name} can't progress any wanted drop right now.`);
		return;
	}
	try {
		await api('/api/channels/select', { id: c.id });
		toast(`Switching to ${c.name}...`);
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
	$('#inv-count').textContent = `${list.length} of ${(state.inventory || []).length} campaigns`;
	for (const chip of document.querySelectorAll('#inv-status .chip')) {
		chip.setAttribute('aria-pressed', String(chip.dataset.status === invFilter.status));
	}
	$('#inv-link').value = invFilter.link;
	if (document.activeElement !== $('#inv-search')) $('#inv-search').value = invFilter.search;

	const root = $('#inventory');
	if (!list.length) {
		root.replaceChildren(state.inventory.length
			? emptyState('No campaigns match these filters', 'Try All, or clear the search.')
			: emptyState('No campaigns yet', 'Campaigns you take part in, and ones found for your games, appear here.'));
		return;
	}
	root.replaceChildren(...list.map(campaignCard));
}

function campaignCard(c) {
	const url = safeURL(c.url);
	const linkURL = safeURL(c.link_url);
	const tags = [];
	if (c.active) tags.push(h('span', { class: 'tag tag-green' }, 'active'));
	else if (c.upcoming) tags.push(h('span', { class: 'tag' }, 'upcoming'));
	else tags.push(h('span', { class: 'tag tag-red' }, 'expired'));
	if (c.discovered) {
		tags.push(h('span', { class: 'tag tag-pink', title: 'Twitch hides the campaign list from this login, so this was found on a live channel.' }, 'found on stream'));
	}
	if (c.linked) tags.push(h('span', { class: 'tag' }, 'linked'));
	else if (linkURL) tags.push(h('a', { href: linkURL, target: '_blank', rel: 'noopener noreferrer', class: 'tag tag-red', title: 'Link your game account to earn these rewards' }, 'not linked ↗'));
	else tags.push(h('span', { class: 'tag tag-red' }, 'not linked'));
	tags.push(h('span', { class: c.finished ? 'tag tag-green' : 'tag' }, `${c.claimed_drops}/${c.total_drops} claimed`));

	return h('article', { class: c.mining_finished && !c.finished ? 'panel campaign dim' : 'panel campaign' },
		h('div', { class: 'campaign-head' },
			thumb(c.game_icon, 'thumb', 48, 64),
			h('div', null,
				url ? h('a', { class: 'campaign-title', href: url, target: '_blank', rel: 'noopener noreferrer' }, c.name) : h('span', { class: 'campaign-title' }, c.name),
				h('div', { class: 'campaign-game' }, c.game_name,
					c.remaining_minutes ? ` · ${fmtMinutes(c.remaining_minutes)} of watching left` : ''),
				h('div', { class: 'campaign-tags' }, tags),
			),
		),
		h('div', { class: 'campaign-dates' },
			h('span', { class: 'muted' }, c.upcoming ? `Starts ${relative(c.starts_at)}` : `Started ${relative(c.starts_at)}`),
			h('span', { class: 'muted' }, c.expired ? `Ended ${relative(c.ends_at)}` : `Ends ${relative(c.ends_at)}`),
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
		? `Needs ${fmtMinutes(d.needed_minutes)} more watching, but ends in ${fmtMinutes(d.minutes_left)}.`
		: null;
	if (d.is_claimed) {
		stateText = 'Claimed ✓';
		stateCls += ' claimed';
	} else if (d.is_ignored && d.ignored_reason === 'too_late') {
		stateText = 'Skipped: can\'t finish in time';
		stateCls += ' warn';
	} else if (d.is_ignored) {
		stateText = d.ignored_reason === 'keyword' ? `Ignored (“${d.ignored_detail}”)` : 'Ignored (needs an ignored drop)';
	} else if (d.is_skipped) {
		stateText = 'Skipped';
	} else if (d.wont_finish) {
		stateText = `${d.current_minutes}/${d.required_minutes} min · won't finish`;
		stateCls += ' warn';
	} else {
		stateText = `${d.current_minutes}/${d.required_minutes} min`;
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
	const time = d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
	if (d.toDateString() === now.toDateString()) return `Today ${time}`;
	const yesterday = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1);
	if (d.toDateString() === yesterday.toDateString()) return `Yesterday ${time}`;
	const opts = { month: 'short', day: 'numeric' };
	if (d.getFullYear() !== now.getFullYear()) opts.year = 'numeric';
	return `${d.toLocaleDateString([], opts)} ${time}`;
}

function renderHistory() {
	const recent = state.history?.recent || [];
	const total = state.history?.total || 0;
	const root = $('#history');
	$('#history-csv').hidden = total === 0;
	$('#history-hint').textContent = total > recent.length
		? `Showing the latest ${recent.length} of ${fmtNumber(total)} claimed drops. The CSV has them all.`
		: 'Every drop TwitchMiner claims is kept here, newest first.';
	if (!recent.length) {
		root.replaceChildren(h('li', null, emptyState('No drops claimed yet', 'Drops appear here as TwitchMiner claims them.')));
		return;
	}
	root.replaceChildren(...recent.map((r) => {
		const bg = art(r.icon, 40, 40);
		return h('li', { class: 'history-row' },
			h('span', { class: 'drop-img', style: bg ? { backgroundImage: bg } : null, 'aria-hidden': 'true' }),
			h('div', { class: 'history-body' },
				h('span', { class: 'history-reward', title: r.drop }, r.rewards || r.drop),
				h('span', { class: 'history-meta' }, [r.game, r.campaign, r.channel ? `on ${r.channel}` : null].filter(Boolean).join(' · '))),
			h('time', { class: 'history-time', datetime: r.time, title: new Date(r.time).toLocaleString() }, fmtDay(new Date(r.time).getTime())),
		);
	}));
}

// ---------- stats ----------

const stats = { days: storage.get('stats-days', 7), data: null, loading: false, shown: false };

// fmtWatch shows a watch time in hours and minutes; long totals in hours.
function fmtWatch(seconds) {
	const mins = Math.round(seconds / 60);
	if (mins < 60) return `${mins}m`;
	const hrs = Math.floor(mins / 60);
	return hrs >= 100 ? `${fmtNumber(hrs)}h` : `${hrs}h ${mins % 60}m`;
}

// dayDate turns a "2006-01-02" day into a local Date at midnight.
const dayDate = (day) => {
	const [y, m, d] = day.split('-').map(Number);
	return new Date(y, m - 1, d);
};

const fmtShortDay = (day) => dayDate(day).toLocaleDateString([], { month: 'short', day: 'numeric' });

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
		if (!stats.data) toast(`Couldn't load stats: ${err.message}`, true);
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
		tile(fmtWatch(v.seconds), 'watched'),
		tile(fmtNumber(v.drops), v.drops === 1 ? 'drop claimed' : 'drops claimed'),
		tile(fmtNumber(v.games.length), v.games.length === 1 ? 'game' : 'games'),
		tile(fmtNumber(v.channels.length), v.channels.length === 1 ? 'channel' : 'channels'),
	);
	renderStatsChart(v.days || []);

	$('#stats-games-count').textContent = v.games.length ? plural(v.games.length, 'game') : '';
	const topGame = Math.max(1, ...v.games.map((g) => g.seconds));
	$('#stats-games').replaceChildren(...(v.games.length
		? v.games.map((g) => statsRow(
			thumb(gameIcon(g.game), 'thumb thumb-sm', 30, 40),
			h('span', { class: 'stats-name', title: g.game }, g.game),
			g.drops ? plural(g.drops, 'drop') : null,
			g.seconds, topGame))
		: [h('li', null, emptyState('Nothing watched yet', 'Games appear here once the miner has watched them.'))]));

	$('#stats-channels-count').textContent = v.channels.length ? plural(v.channels.length, 'channel') : '';
	const topChannel = Math.max(1, ...v.channels.map((c) => c.seconds));
	$('#stats-channels').replaceChildren(...(v.channels.length
		? v.channels.map((c) => statsRow(
			null,
			h('a', { class: 'stats-name', href: `https://www.twitch.tv/${encodeURIComponent(c.channel)}`, target: '_blank', rel: 'noopener noreferrer', title: c.channel }, c.name || c.channel),
			(c.games || []).join(', ') || null,
			c.seconds, topChannel))
		: [h('li', null, emptyState('Nothing watched yet', 'Channels appear here once the miner has watched them.'))]));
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
		root.replaceChildren(emptyState('No watch time in this range', 'The chart fills in as the miner watches streams.'));
		return;
	}
	const top = Math.max(...days.map((d) => d.seconds));
	const width = days.length * 10;
	const height = 100;
	const gap = days.length > 60 ? 0 : 2;
	const today = new Date().toDateString();
	const bars = days.map((d, i) => {
		const hgt = d.seconds ? Math.max(1, (d.seconds / top) * height) : 0;
		const tip = `${dayDate(d.day).toLocaleDateString([], { weekday: 'short', month: 'short', day: 'numeric', year: 'numeric' })}: ${fmtWatch(d.seconds)}${d.drops ? `, ${plural(d.drops, 'drop')}` : ''}`;
		return svg('g', { class: dayDate(d.day).toDateString() === today ? 'bar today' : 'bar' },
			svg('title', null, document.createTextNode(tip)),
			svg('rect', { class: 'bar-hit', x: i * 10, y: 0, width: 10, height }),
			hgt ? svg('rect', { class: 'bar-fill', x: i * 10 + gap / 2, y: height - hgt, width: 10 - gap, height: hgt }) : null);
	});
	const chart = svg('svg', { viewBox: `0 0 ${width} ${height}`, preserveAspectRatio: 'none', role: 'img', 'aria-label': `Watch time per day, up to ${fmtWatch(top)} a day` }, ...bars);
	const mid = days[Math.floor((days.length - 1) / 2)];
	root.replaceChildren(
		h('div', { class: 'chart-top' }, h('span', null, `${fmtWatch(top)} max`)),
		h('div', { class: 'chart-plot' }, chart),
		h('div', { class: 'chart-axis' },
			h('span', null, fmtShortDay(days[0].day)),
			days.length > 2 ? h('span', null, fmtShortDay(mid.day)) : null,
			h('span', null, fmtShortDay(days.at(-1).day))),
	);
}

// ---------- settings ----------

const BENEFITS = [
	['BADGE', 'Badges'],
	['EMOTE', 'Emotes'],
	['DIRECT_ENTITLEMENT', 'In-game items'],
	['UNKNOWN', 'Other rewards'],
];

const ALERT_EVENTS = [
	['campaign_started', 'Campaign started', 'A new campaign for a game you\'d mine'],
	['drop_claimed', 'Drop received', 'Each reward the miner claims'],
	['campaign_completed', 'Campaign completed', 'Every drop in a campaign is claimed'],
	['login_required', 'Login needed', 'Twitch logged the miner out; includes the new code'],
	['update_needed', 'Update needed', 'Twitch changed something the miner relies on'],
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
		...BENEFITS.map(([key, label]) =>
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

	$('#alert-events').replaceChildren(
		...ALERT_EVENTS.map(([key, label, detail]) =>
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
	hint.textContent = connected
		? 'Choose what to hear about. Alerts go to every connected channel.'
		: 'Connect Telegram, Discord or a webhook below to start receiving alerts.';
	hint.classList.toggle('warn', !connected);

	// The server never sends secrets back; it only says whether they're set.
	const alertState = (id, on) => {
		const tag = $(id);
		tag.textContent = on ? 'on' : 'off';
		tag.className = on ? 'tag tag-green' : 'tag';
	};
	alertState('#telegram-state', s.telegram_configured);
	alertState('#discord-state', s.discord_configured);
	// Blank fields keep the saved secret, so say so without taking much room.
	$('#telegram-token').placeholder = s.telegram_token_set ? 'Saved (hidden)' : '123456789:ABC-DEF...';
	$('#discord-webhook').placeholder = s.discord_configured ? 'Saved (hidden). Paste a new URL to replace it.' : 'https://discord.com/api/webhooks/...';
	renderTelegramChats();
	$('#telegram-test').disabled = !s.telegram_configured;
	$('#telegram-clear').disabled = !s.telegram_token_set && !s.telegram_chat_id;
	$('#discord-test').disabled = !s.discord_configured;
	$('#discord-clear').disabled = !s.discord_configured;
	alertState('#webhook-state', s.webhook_configured);
	$('#webhook-url').placeholder = s.webhook_configured ? 'Saved (hidden). Paste a new URL to replace it.' : 'https://...';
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
		return toast('Enter both times, like 08:00 and 23:00.', true);
	}
	saveSettings({ mining_hours_enabled: enabled, mining_hours_start: start, mining_hours_end: end },
		enabled ? `Mining only between ${start} and ${end}` : 'Mining hours off');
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
	tag.textContent = set ? 'on' : 'off';
	tag.className = set ? 'tag tag-green' : 'tag';
	$('#password-hint').textContent = fixed
		? 'The password is set when TwitchMiner starts (TWITCHMINER_PASSWORD or -password), so change it there.'
		: set
			? 'Browsers must sign in before they can see or control the miner. Setting a new password signs out every other browser.'
			: 'Anyone who can open this dashboard can control the miner. Set a password to make them sign in first.';
	$('#password-hint').classList.toggle('warn', !set);
	$('#password-field').hidden = fixed;
	$('#password-label').textContent = set ? 'New password' : 'Password';
	$('#password-save').hidden = fixed;
	$('#password-save').textContent = set ? 'Change password' : 'Set password';
	$('#password-clear').hidden = fixed || !set;
	$('#signout').hidden = !set;
}

$('#password-save').addEventListener('click', async () => {
	const input = $('#dashboard-password');
	if (input.value.length < 8) return toast('The password needs at least 8 characters.', true);
	await saveSettings({ dashboard_password: input.value }, 'Dashboard password saved');
	input.value = '';
});

$('#password-clear').addEventListener('click', () =>
	confirmDialog('Remove the dashboard password?', 'Anyone who can reach the dashboard can then control the miner without signing in.', 'Remove', () =>
		saveSettings({ clear_dashboard_password: true }, 'Dashboard password removed')));

$('#signout').addEventListener('click', () =>
	api('/api/signout').then(signIn).catch((err) => toast(err.message, true)));

// ---------- campaign alerts ----------

$('#telegram-save').addEventListener('click', async () => {
	const token = $('#telegram-token');
	await saveSettings({ telegram_bot_token: token.value.trim(), telegram_chat_id: $('#telegram-chat').value.trim() }, 'Telegram settings saved');
	token.value = '';
});

$('#discord-save').addEventListener('click', async () => {
	const hook = $('#discord-webhook');
	await saveSettings({ discord_webhook_url: hook.value.trim() }, 'Discord webhook saved');
	hook.value = '';
});

$('#telegram-clear').addEventListener('click', () => saveSettings({ clear_telegram: true }, 'Telegram alerts removed'));

$('#webhook-save').addEventListener('click', async () => {
	const hook = $('#webhook-url');
	await saveSettings({ webhook_url: hook.value.trim(), webhook_format: $('#webhook-format').value }, 'Webhook saved');
	hook.value = '';
});
$('#webhook-clear').addEventListener('click', () => saveSettings({ clear_webhook: true }, 'Webhook alerts removed'));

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
		h('p', { class: 'chat-finder-hint' }, chats.length
			? 'Pick the chat to send alerts to. The bot also replied there with its chat ID.'
			: 'Waiting for a message: open your bot in Telegram and send it anything. It replies with your chat ID, and the chat appears here.'),
		...chats.map((c) => h('div', { class: 'chat-row' },
			h('div', { class: 'chat-row-body' },
				h('span', { class: 'name' }, c.name || 'Unnamed chat'),
				h('span', { class: 'muted small' }, `${c.type || 'chat'} · ${c.id}`)),
			h('button', {
				type: 'button',
				class: 'btn-ghost small-btn',
				'aria-label': `Use ${c.name || c.id} for alerts`,
				onclick: () => saveSettings({ telegram_chat_id: c.id }, 'Telegram chat saved'),
			}, 'Use'))),
	);
}
$('#discord-clear').addEventListener('click', () => saveSettings({ clear_discord: true }, 'Discord alerts removed'));

const ALERT_TARGETS = { telegram: 'Telegram', discord: 'Discord', webhook: 'the webhook' };
for (const [target, name] of Object.entries(ALERT_TARGETS)) {
	$(`#${target}-test`).addEventListener('click', async (e) => {
		const btn = e.currentTarget;
		btn.disabled = true;
		try {
			await api('/api/alerts/test', { target });
			toast(`Test alert sent to ${name}`);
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
	btn.textContent = state.paused ? 'Resume mining' : 'Pause';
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
		h('strong', null, 'TwitchMiner needs an update. '),
		`Twitch no longer accepts ${ops.length === 1 ? 'this request' : 'these requests'}: ${ops.join(', ')}. Mining may not work until you update. `,
		h('a', { href: RELEASES_URL, target: '_blank', rel: 'noopener noreferrer' }, 'Get the latest version'),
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
			h('strong', null, `TwitchMiner ${rel.version} is available. `),
			`You're running ${state.version}. `,
			h('a', { href: url, target: '_blank', rel: 'noopener noreferrer' }, 'See what\'s new and download')),
		h('button', {
			type: 'button',
			class: 'btn-ghost small-btn',
			onclick: () => {
				storage.set('dismissed-update', rel.version);
				renderUpdate();
			},
		}, 'Dismiss'),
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
		parts.push(ago < 60000 ? 'Checked just now' : `Checked ${fmtSpan(ago)} ago`);
	}
	if (next) {
		const left = new Date(next).getTime() - Date.now();
		parts.push(left < 60000 ? (left > 0 ? 'next in <1m' : 'next check due') : `next in ${fmtSpan(left)}`);
	}
	el.textContent = parts.join(' · ');
	el.title = next ? `Next check at ${new Date(next).toLocaleTimeString()}` : '';
	el.hidden = false;
}

async function checkNow(e) {
	const btn = e.currentTarget;
	btn.disabled = true;
	try {
		await api('/api/reload');
		toast(state.paused ? 'Checking for campaigns after mining resumes' : 'Checking for new campaigns...');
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
	saveSettings({ check_updates: e.target.checked }, e.target.checked ? 'Checking for new versions' : 'Not checking for new versions'));

$('#blacklist-save').addEventListener('click', () => {
	const lines = $('#blacklist').value.split('\n');
	saveSettings({ drop_name_blacklist: lines }, 'Ignored drops saved');
});

$('#preferred-save').addEventListener('click', () => {
	const check = Number($('#preferred-check').value);
	if (!Number.isInteger(check) || check < 1 || check > 1440) {
		return toast('The live check interval must be a whole number of minutes between 1 and 1440.', true);
	}
	saveSettings({
		preferred_channels: $('#preferred').value.split('\n'),
		preferred_check_minutes: check,
	}, 'Preferred channels saved');
});

$('#blocked-save').addEventListener('click', () =>
	saveSettings({ blocked_channels: $('#blocked').value.split('\n') }, 'Blocked channels saved'));

$('#connection-save').addEventListener('click', () => {
	const refresh = Number($('#refresh').value);
	if (!Number.isInteger(refresh) || refresh < 5 || refresh > 1440) {
		return toast('The reload interval must be a whole number of minutes between 5 and 1440.', true);
	}
	const check = Number($('#campaign-check').value);
	if (!Number.isInteger(check) || check < 1 || check > 1440) {
		return toast('The campaign check interval must be a whole number of minutes between 1 and 1440.', true);
	}
	const hideExpired = Number($('#hide-expired').value);
	if (!Number.isInteger(hideExpired) || hideExpired < 0 || hideExpired > 2160) {
		return toast('Hiding ended campaigns must be a whole number of hours between 0 and 2160.', true);
	}
	saveSettings({
		minimum_refresh_interval_minutes: refresh,
		campaign_check_minutes: check,
		hide_expired_after_hours: hideExpired,
		connection_quality: Number($('#quality').value),
		proxy: $('#proxy').value.trim(),
	}, 'Connection settings saved');
});

$('#reload').addEventListener('click', checkNow);

$('#logout').addEventListener('click', () =>
	confirmDialog('Log out of Twitch?', 'TwitchMiner forgets its saved login and shows a new activation code. Your settings are kept.', 'Log out', () =>
		api('/api/logout').then(() => toast('Logged out')).catch((err) => toast(err.message, true))));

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
				h('button', { type: 'button', class: 'btn-ghost', onclick: close }, 'Cancel'),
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
const plural = (n, word) => `${n} ${word}${n === 1 ? '' : 's'}`;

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
	if (!g || !(g.active || g.upcoming)) return 'No campaign right now';
	const parts = [];
	if (g.active) parts.push(plural(g.active, 'active campaign'));
	else parts.push(`Starts ${relative(new Date(g.starts).toISOString())}`);
	parts.push(g.toMine ? `${plural(g.toMine, 'drop')} to mine` : 'nothing left to mine');
	if (Number.isFinite(g.ends)) parts.push(`ends ${relative(new Date(g.ends).toISOString())}`);
	return parts.join(' · ');
}

function addGame(name) {
	name = name.trim();
	if (!name || !state.settings) return;
	if (isListed(name)) return toast(`${name} is already on your watch list.`);
	const known = gameCatalog().find((g) => sameName(g.name, name));
	if (known) name = known.name;
	setWatchList([...listedGames(), name], `Added ${name}`);
}

function removeGame(name) {
	setWatchList(listedGames().filter((g) => g !== name), `Removed ${name}`);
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
	$('#watch-hint').textContent = state.settings.priority_ending_soonest
		? 'Games are mined by whichever campaign ends soonest. Drag to set the order used for ties.'
		: 'Mined from top to bottom. Drag a game to change its priority.';
	$('#watch-count').textContent = list.length ? plural(list.length, 'game') : '';
	$('#games').replaceChildren(
		...(list.length
			? list.map((name, i) => watchRow(name, i, list.length, byName.get(name.toLowerCase())))
			: [h('li', { class: 'empty' }, 'Your watch list is empty. Search above or add a game from the list.')]),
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
			title: 'Drag to reorder',
			'aria-label': `${name}, priority ${i + 1} of ${total}. Use arrow keys to move.`,
			onkeydown: (e) => keyMove(e, i),
		}, h('span', { class: 'grip', 'aria-hidden': 'true' })),
		h('span', { class: 'rank' }, i + 1),
		thumb(g?.icon || savedIcon(name), 'thumb thumb-sm', 30, 40),
		h('div', { class: 'game-row-body' },
			h('span', { class: 'name', title: name }, name),
			h('span', { class: g?.toMine ? 'game-row-meta' : 'game-row-meta dim' }, gameMeta(g))),
		h('button', { class: 'icon-btn remove', type: 'button', title: 'Remove', 'aria-label': `Remove ${name}`, onclick: () => removeGame(name) }, '✕'),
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
		root.replaceChildren(h('li', { class: 'empty' }, state.inventory.length ? 'No game has an open campaign right now.' : 'Campaigns are still loading.'));
		$('#games-add-all').disabled = true;
		return;
	}
	root.replaceChildren(...catalog.map((g) => {
		const listed = isListed(g.name);
		return h('li', { class: listed ? 'available-item listed' : 'available-item' },
			thumb(g.icon, 'thumb', 36, 48),
			h('div', { class: 'available-body' },
				h('div', { class: 'available-name' }, g.name, ' ',
					(g.active || g.upcoming) && !g.linked ? h('span', { class: 'tag tag-red', title: 'Link your game account on Twitch to earn these rewards' }, 'not linked') : null),
				h('div', { class: 'available-meta' }, gameMeta(g)),
				g.rewards.length ? h('div', { class: 'available-rewards', title: g.rewards.join('\n') }, g.rewards.join(' · ')) : null,
			),
			listed
				? h('span', { class: 'added' }, 'Added ✓')
				: h('button', { type: 'button', class: 'btn-ghost small-btn', 'aria-label': `Add ${g.name}`, onclick: () => addGame(g.name) }, 'Add'),
		);
	}));
	$('#games-add-all').disabled = catalog.every((g) => isListed(g.name));
}

$('#games-add-all').addEventListener('click', () => {
	const extra = gameCatalog().map((g) => g.name).filter((name) => !isListed(name));
	if (extra.length) setWatchList([...listedGames(), ...extra], `Added ${plural(extra.length, 'game')}`);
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
			typed ? `${typed} is already on your watch list.` : 'Every game with a campaign is on your list. Type a name to add another game.'));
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
				h('div', { class: 'suggestion-name' }, item.custom ? `Add “${item.name}”` : item.name),
				h('div', { class: 'suggestion-meta' }, item.custom ? 'Mining starts once Twitch shows you a campaign for it.' : gameMeta(item.game))),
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
	settings: () => { renderSettings(); renderGamesTab(); renderWanted(); renderProgress(); renderUpdate(); },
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

showTab(activeTab);
renderLogin();
renderProgress();
renderWanted();
renderChannels();
renderInventory();
renderHistory();
connect();
