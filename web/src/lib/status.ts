// The word, icon and tone of a kid's state (review: never colour alone).

import type { Today } from './api.ts';
import { t, when } from './i18n.svelte.ts';

export interface StatusView {
	word: string;
	icon: string;
	tone: 'ok' | 'bad' | 'warn' | 'muted';
}

export function statusView(d: Today): StatusView {
	if (d.locked) {
		return { word: d.lock_until ? t('status.locked_until', when(d.lock_until)) : t('status.locked'), icon: 'lock', tone: 'bad' };
	}
	if (d.window.has_windows && !d.window.open) {
		return {
			word: d.window.next ? t('status.outside_until', when(d.window.next)) : t('status.outside'),
			icon: 'moon',
			tone: 'warn'
		};
	}
	switch (d.status) {
		case 'used_up':
			return { word: t('status.used_up'), icon: 'hourglass', tone: 'bad' };
		case 'active':
			return { word: d.device ? t('status.active_on', d.device) : t('status.active'), icon: 'play', tone: 'ok' };
		case 'offline':
			return { word: t('status.offline'), icon: 'off', tone: 'muted' };
		default:
			return { word: t('status.idle'), icon: 'user', tone: 'muted' };
	}
}

/** The one number on the card: minutes until today's time ends, or null (no limit). */
export function leftNow(d: Today, now = new Date()): number | null {
	if (d.locked || (d.window.has_windows && !d.window.open)) return 0;
	if (d.ends_at) {
		// Counts down between updates; never above what the server said, so
		// a phone clock a few seconds behind doesn't add a minute.
		const left = Math.max(0, Math.ceil((new Date(d.ends_at).getTime() - now.getTime()) / 60000));
		return d.left_min === null ? left : Math.min(left, d.left_min);
	}
	return d.left_min;
}

/** The line under the number: when and why the day ends. */
export function endsLine(d: Today): string {
	if (d.locked) return '';
	if (d.window.has_windows && !d.window.open) return d.window.next ? t('ends.next', when(d.window.next)) : '';
	if (d.ends_at && d.ends_by === 'window') return t('ends.window', when(d.ends_at));
	if (d.ends_at && d.ends_by === 'budget') return t('ends.budget', when(d.ends_at));
	if (d.budget_min === null && !d.window.has_windows) return t('ends.none');
	if (d.budget_min === null) return t('ends.free_today');
	return '';
}
