// The rules of the pull-to-refresh gesture, apart from the DOM events so
// they can be tested on their own (PullToRefresh.svelte uses them).

/** How far the indicator must be pulled (in px) to refresh on release. */
export const THRESHOLD = 72;
/** The indicator never moves further than this. */
export const MAX = 120;
/** Finger movement (px) before the direction of a gesture is decided. */
export const SLOP = 8;

/** The indicator's distance for a finger distance: half of it, softening towards MAX. */
export function resist(dy: number): number {
	if (dy <= 0) return 0;
	const d = dy / 2;
	if (d <= THRESHOLD) return d;
	// Past the threshold, the pull gets stiffer and stops at MAX.
	const over = d - THRESHOLD;
	const room = MAX - THRESHOLD;
	return THRESHOLD + room * (1 - Math.exp(-over / room));
}

/**
 * Whether a finger movement (from the start of the touch) is a pull down:
 * undecided while within SLOP, then a pull only if it goes down more than
 * sideways.
 */
export function direction(dx: number, dy: number): 'pending' | 'pull' | 'none' {
	if (Math.hypot(dx, dy) < SLOP) return 'pending';
	return dy > 0 && dy > Math.abs(dx) ? 'pull' : 'none';
}

/**
 * Whether a touch on target may start a pull: only at the very top of the
 * page, not in a dialog or sheet, not in a form field and not in an area
 * that scrolls sideways or up (a pull there belongs to that area).
 */
export function canStart(target: EventTarget | null, scrollY: number): boolean {
	if (scrollY > 0) return false;
	if (!(target instanceof Element)) return true;
	if (target.closest('dialog, input, textarea, select, [contenteditable], [data-no-pull]')) return false;
	if (document.querySelector('dialog[open]')) return false;
	for (let el: Element | null = target; el && el !== document.body; el = el.parentElement) {
		const st = getComputedStyle(el);
		if (/(auto|scroll)/.test(st.overflowX) && el.scrollWidth > el.clientWidth) return false;
		if (/(auto|scroll)/.test(st.overflowY) && el.scrollTop > 0) return false;
	}
	return true;
}
