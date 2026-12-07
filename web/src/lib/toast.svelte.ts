// One toast at a time, with an optional action ("Rückgängig"). It stays
// 10 seconds and pauses while it has focus or the pointer (WCAG 2.2.1).

export interface Toast {
	id: number;
	text: string;
	kind: 'ok' | 'error';
	action?: { label: string; run: () => void | Promise<void> };
}

export const toasts = $state({ current: null as Toast | null, paused: false });

let seq = 0;
let timer: ReturnType<typeof setTimeout> | undefined;
let left = 0;
let started = 0;

function arm(ms: number) {
	clearTimeout(timer);
	left = ms;
	started = Date.now();
	timer = setTimeout(() => (toasts.current = null), ms);
}

export function toast(text: string, action?: Toast['action'], kind: Toast['kind'] = 'ok') {
	toasts.current = { id: ++seq, text, kind, action };
	toasts.paused = false;
	arm(action ? 10000 : 5000);
}

export function toastError(err: unknown) {
	const msg = err instanceof Error && err.message ? err.message : String(err);
	toast(msg, undefined, 'error');
}

export function pauseToast() {
	if (toasts.paused || !toasts.current) return;
	toasts.paused = true;
	clearTimeout(timer);
	left -= Date.now() - started;
}

export function resumeToast() {
	if (!toasts.paused || !toasts.current) return;
	toasts.paused = false;
	arm(Math.max(left, 2000));
}

export function closeToast() {
	clearTimeout(timer);
	toasts.current = null;
}
