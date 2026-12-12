<script lang="ts">
	// Pull to refresh (issue #11): the installed app (display: standalone)
	// has no browser gesture for it, so the app brings its own. A pull down
	// from the very top shows a spinner that drops in from above; released
	// past THRESHOLD, it stays and spins until onrefresh is done. Touch only:
	// on desktops the side bar has a button and F5 does the same.
	import { t } from '../i18n.svelte.ts';
	import { MAX, THRESHOLD, canStart, direction, resist } from '../pull.ts';

	let {
		onrefresh,
		refreshing = false
	}: { onrefresh: () => Promise<unknown>; refreshing?: boolean } = $props();

	let dist = $state(0);
	let dragging = $state(false);
	let progress = $derived(Math.min(1, dist / THRESHOLD));

	let tracking: 'no' | 'pending' | 'pull' = 'no';
	let x0 = 0;
	let y0 = 0;

	function start(e: TouchEvent) {
		tracking = 'no';
		if (refreshing || e.touches.length !== 1 || !canStart(e.target, window.scrollY)) return;
		x0 = e.touches[0].clientX;
		y0 = e.touches[0].clientY;
		tracking = 'pending';
	}

	function move(e: TouchEvent) {
		if (tracking === 'no') return;
		if (e.touches.length !== 1) return cancel();
		const dx = e.touches[0].clientX - x0;
		const dy = e.touches[0].clientY - y0;
		if (tracking === 'pending') {
			const dir = direction(dx, dy);
			if (dir === 'pending') return;
			if (dir === 'none') {
				tracking = 'no';
				return;
			}
			tracking = 'pull';
			dragging = true;
		}
		// Ours now: no scrolling, rubber band or browser refresh.
		if (e.cancelable) e.preventDefault();
		dist = resist(dy);
	}

	async function end() {
		if (tracking !== 'pull') {
			tracking = 'no';
			return;
		}
		tracking = 'no';
		dragging = false;
		if (dist < THRESHOLD) {
			dist = 0;
			return;
		}
		dist = THRESHOLD;
		try {
			await onrefresh();
		} finally {
			dist = 0;
		}
	}

	function cancel() {
		tracking = 'no';
		dragging = false;
		if (!refreshing) dist = 0;
	}

	$effect(() => {
		// touchmove must not be passive, or preventDefault is ignored.
		window.addEventListener('touchstart', start, { passive: true });
		window.addEventListener('touchmove', move, { passive: false });
		window.addEventListener('touchend', end);
		window.addEventListener('touchcancel', cancel);
		return () => {
			window.removeEventListener('touchstart', start);
			window.removeEventListener('touchmove', move);
			window.removeEventListener('touchend', end);
			window.removeEventListener('touchcancel', cancel);
		};
	});

	// A refresh from elsewhere (button, F5) shows the spinner too.
	let shown = $derived(refreshing ? Math.max(dist, THRESHOLD) : dist);
</script>

<div
	class="ptr"
	class:dragging
	class:busy={refreshing}
	class:armed={dragging && dist >= THRESHOLD}
	style:transform="translate(-50%, {Math.min(shown, MAX)}px)"
	style:opacity={refreshing ? 1 : progress}
	data-testid="ptr"
	aria-hidden="true"
>
	<svg viewBox="0 0 24 24" width="22" height="22" style:transform={refreshing ? undefined : `rotate(${progress * 270}deg)`}>
		<circle
			cx="12"
			cy="12"
			r="9"
			fill="none"
			stroke="currentColor"
			stroke-width="2.5"
			stroke-linecap="round"
			stroke-dasharray="56.5"
			stroke-dashoffset={refreshing ? 40 : 56.5 * (1 - progress * 0.8)}
		/>
	</svg>
</div>
<p class="sr-only" role="status">{refreshing ? t('app.refreshing') : ''}</p>

<style>
	.ptr {
		position: fixed;
		z-index: 20;
		left: 50%;
		top: calc(env(safe-area-inset-top) - 2.75rem);
		width: 2.5rem;
		height: 2.5rem;
		display: grid;
		place-items: center;
		border-radius: 50%;
		background: var(--card);
		color: var(--muted);
		border: 1px solid var(--line);
		box-shadow: 0 2px 10px rgb(0 0 0 / 0.18);
		pointer-events: none;
		transition:
			transform 0.25s cubic-bezier(0.2, 0.9, 0.3, 1.2),
			opacity 0.2s;
	}
	.ptr.dragging {
		transition: none;
	}
	.ptr.armed,
	.ptr.busy {
		color: var(--accent);
	}
	.ptr.busy svg {
		animation: spin 0.8s linear infinite;
	}
	@keyframes spin {
		to {
			transform: rotate(360deg);
		}
	}
	@media (prefers-reduced-motion: reduce) {
		/* No spring: the spinner snaps into place and back. */
		.ptr {
			transition: none;
		}
		.ptr.busy svg {
			animation-duration: 1.6s;
		}
	}
	.sr-only {
		position: absolute;
		width: 1px;
		height: 1px;
		margin: -1px;
		overflow: hidden;
		clip-path: inset(50%);
		white-space: nowrap;
	}
</style>
