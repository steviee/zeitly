// Actions used from several screens, with their toasts.

import { del, post, type Grant } from './api.ts';
import { t, hm, dur } from './i18n.svelte.ts';
import { toast, toastError } from './toast.svelte.ts';

export async function grant(personId: number, name: string, minutes: number, done?: () => void) {
	try {
		const g = await post<Grant>(`/persons/${personId}/grant`, { minutes });
		const text = g.window_until
			? t('toast.granted_window', minutes, name, hm(g.window_until))
			: t('toast.granted', minutes, name);
		toast(
			text,
			g.id
				? {
						label: t('common.undo'),
						run: async () => {
							try {
								await del(`/persons/${personId}/grants/${g.id}`);
								toast(t('toast.undone'));
								done?.();
							} catch (e) {
								toastError(e);
							}
						}
					}
				: undefined
		);
		done?.();
	} catch (e) {
		toastError(e);
	}
}

export async function lock(personId: number, name: string, until: Date | null, done?: () => void) {
	try {
		await post(`/persons/${personId}/lock`, { until: until?.toISOString() ?? null });
		toast(until ? t('toast.locked_until', name, hm(until)) : t('toast.locked', name));
		done?.();
	} catch (e) {
		toastError(e);
	}
}

export async function unlock(personId: number, name: string, done?: () => void) {
	try {
		await post(`/persons/${personId}/unlock`);
		toast(t('toast.unlocked', name));
		done?.();
	} catch (e) {
		toastError(e);
	}
}

export async function decide(id: number, person: string, approve: boolean, minutes: number, done?: () => void) {
	try {
		await post(`/requests/${id}/decide`, { approve, minutes });
		toast(approve ? t('toast.approved', dur(minutes), person) : t('toast.denied', person));
	} catch (e) {
		toastError(e);
	}
	done?.();
}

export async function sendMessage(personId: number, name: string, text: string, ackRequired: boolean, sound: boolean, done?: () => void): Promise<boolean> {
	try {
		await post(`/persons/${personId}/messages`, { text, ack_required: ackRequired, sound });
		toast(t('toast.message_sent', name));
		done?.();
		return true;
	} catch (e) {
		toastError(e);
		return false;
	}
}

export async function withdrawMessage(personId: number, id: number, done?: () => void) {
	try {
		await del(`/persons/${personId}/messages/${id}`);
		toast(t('toast.message_withdrawn'));
	} catch (e) {
		toastError(e);
	}
	done?.();
}
