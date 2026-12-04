'use strict';

// Translations. The catalogs at /static/i18n/<code>.json are the same files
// the server uses. Text missing from a catalog falls back to English.

const LANGUAGES = [
	['en', 'English'],
	['de', 'Deutsch'],
	['es', 'Español'],
	['fr', 'Français'],
	['pl', 'Polski'],
	['uk', 'Українська'],
];

const PLURAL_FORMS = ['zero', 'one', 'two', 'few', 'many', 'other'];

const i18n = { lang: 'en', setting: null, catalog: {}, fallback: {}, plurals: new Intl.PluralRules('en') };

// flatten turns nested catalog objects into dotted keys. An object made only
// of plural forms stays an object.
function flattenCatalog(tree, prefix = '', out = {}) {
	for (const [key, value] of Object.entries(tree || {})) {
		const name = prefix ? `${prefix}.${key}` : key;
		const isPlural = value && typeof value === 'object' && Object.keys(value).length > 0
			&& Object.keys(value).every((k) => PLURAL_FORMS.includes(k));
		if (typeof value === 'string' || isPlural) out[name] = value;
		else if (value && typeof value === 'object') flattenCatalog(value, name, out);
	}
	return out;
}

async function fetchCatalog(code) {
	const res = await fetch(`/static/i18n/${code}.json`);
	if (!res.ok) throw new Error(res.statusText);
	return flattenCatalog(await res.json());
}

// pickLanguage resolves a setting: a known code, or "" for the browser's
// first language that has a catalog.
function pickLanguage(setting) {
	const known = (code) => LANGUAGES.some(([c]) => c === code);
	if (setting && known(setting)) return setting;
	for (const tag of navigator.languages || [navigator.language || 'en']) {
		const base = String(tag).toLowerCase().split('-')[0];
		if (known(base)) return base;
	}
	return 'en';
}

// setLanguage loads the catalog for a setting and translates the page. It
// resolves to whether the language changed.
async function setLanguage(setting) {
	setting = setting || '';
	try {
		localStorage.setItem('language', JSON.stringify(setting));
	} catch {
		/* storage unavailable */
	}
	const code = pickLanguage(setting);
	i18n.setting = setting;
	if (!Object.keys(i18n.fallback).length) {
		i18n.fallback = await fetchCatalog('en').catch(() => ({}));
	}
	if (code === i18n.lang && Object.keys(i18n.catalog).length) return false;
	i18n.catalog = code === 'en' ? i18n.fallback : await fetchCatalog(code).catch(() => i18n.fallback);
	i18n.lang = code;
	i18n.plurals = new Intl.PluralRules(code);
	document.documentElement.lang = code;
	applyI18n(document);
	return true;
}

// savedLanguage is the language setting last seen, so the page starts in it
// before the server has sent the settings.
function savedLanguage() {
	try {
		return JSON.parse(localStorage.getItem('language')) || '';
	} catch {
		return '';
	}
}

// t translates key, filling {name} placeholders from args. A plural value
// picks its form by args.n. Numbers are formatted for the language.
function t(key, args) {
	let value = i18n.catalog[key] ?? i18n.fallback[key];
	if (value === undefined) return key;
	if (typeof value === 'object') {
		const fallback = i18n.fallback[key];
		const form = i18n.plurals.select(args?.n ?? 0);
		value = value[form] ?? value.other ?? (typeof fallback === 'object' ? fallback.other : key);
	}
	if (!args) return value;
	return value.replace(/\{(\w+)\}/g, (match, name) => {
		if (!(name in args)) return match;
		const v = args[name];
		return typeof v === 'number' ? new Intl.NumberFormat(i18n.lang).format(v) : String(v);
	});
}

// applyI18n translates elements marked in the HTML: data-i18n sets the
// text, data-i18n-placeholder, -title and -aria-label set attributes.
function applyI18n(root) {
	for (const el of root.querySelectorAll('[data-i18n]')) el.textContent = t(el.dataset.i18n);
	for (const [attr, prop] of [['placeholder', 'i18nPlaceholder'], ['title', 'i18nTitle'], ['aria-label', 'i18nAriaLabel']]) {
		for (const el of root.querySelectorAll(`[data-i18n-${attr}]`)) el.setAttribute(attr, t(el.dataset[prop]));
	}
}
