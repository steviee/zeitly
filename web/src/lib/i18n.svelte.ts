// Texts of the parent app. German for de-* (DACH and the rest), English
// for everything else (PWA spec 7). Catalogs are flat JSON; a Go test checks
// both have the same keys. Placeholders are {0}, {1}, …

import de from './i18n/de.json';
import en from './i18n/en.json';

export type Lang = 'de' | 'en';
const catalogs: Record<Lang, Record<string, string>> = { de, en };

function initial(): Lang {
	if (typeof localStorage !== 'undefined') {
		const saved = localStorage.getItem('zeitly.lang');
		if (saved === 'de' || saved === 'en') return saved;
	}
	const langs = typeof navigator !== 'undefined' ? navigator.languages ?? [navigator.language] : [];
	return langs.some((l) => l.toLowerCase().startsWith('de')) ? 'de' : 'en';
}

export const i18n = $state({ lang: initial() as Lang });

export function setLang(l: Lang) {
	i18n.lang = l;
	localStorage.setItem('zeitly.lang', l);
	document.documentElement.lang = l;
}

/** t translates a key; {0}… are replaced by args. */
export function t(key: string, ...args: (string | number)[]): string {
	const s = catalogs[i18n.lang][key] ?? catalogs.en[key] ?? key;
	return s.replace(/\{(\d+)\}/g, (_, i) => String(args[Number(i)] ?? ''));
}

/** n picks key.one or key.other for count n and passes n as {0}. */
export function n(key: string, count: number, ...args: (string | number)[]): string {
	return t(key + (count === 1 ? '.one' : '.other'), count, ...args);
}

export function locale(): string {
	return i18n.lang === 'de' ? 'de-DE' : 'en-GB';
}

/** hm formats a time as 14:05. */
export function hm(d: string | Date): string {
	return new Date(d).toLocaleTimeString(locale(), { hour: '2-digit', minute: '2-digit', hour12: false });
}

/** when says "14:05", "morgen 07:00" or "Fr 07:00" relative to now. */
export function when(d: string | Date, now = new Date()): string {
	const x = new Date(d);
	const day = (a: Date) => new Date(a.getFullYear(), a.getMonth(), a.getDate()).getTime();
	const diff = Math.round((day(x) - day(now)) / 86400000);
	if (diff === 0) return hm(x);
	if (diff === 1) return t('when.tomorrow', hm(x));
	return x.toLocaleDateString(locale(), { weekday: 'short' }) + ' ' + hm(x);
}

/** dur formats minutes as "45 Min." / "1:30 Std.". */
export function dur(min: number): string {
	if (min < 60) return t('dur.min', min);
	const h = Math.floor(min / 60);
	const m = min % 60;
	return m === 0 ? t('dur.h', h) : t('dur.hmin', h, String(m).padStart(2, '0'));
}

/** ago says how long ago something was, in words. */
export function ago(d: string | Date, now = new Date()): string {
	const s = Math.round((now.getTime() - new Date(d).getTime()) / 1000);
	const rtf = new Intl.RelativeTimeFormat(locale(), { numeric: 'auto' });
	if (s < 60) return t('ago.now');
	if (s < 3600) return rtf.format(-Math.round(s / 60), 'minute');
	if (s < 86400) return rtf.format(-Math.round(s / 3600), 'hour');
	return rtf.format(-Math.round(s / 86400), 'day');
}

export const weekdays = (): string[] => {
	// 0 = Sunday, as in the API.
	const base = new Date(2026, 0, 4); // a Sunday
	return Array.from({ length: 7 }, (_, i) =>
		new Date(base.getTime() + i * 86400000).toLocaleDateString(locale(), { weekday: 'long' })
	);
};

export const weekdaysShort = (): string[] => {
	const base = new Date(2026, 0, 4);
	return Array.from({ length: 7 }, (_, i) =>
		new Date(base.getTime() + i * 86400000).toLocaleDateString(locale(), { weekday: 'short' }).replace('.', '')
	);
};
