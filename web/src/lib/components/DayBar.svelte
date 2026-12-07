<script lang="ts">
	// Today as a timeline from 0 to 24 h: allowed windows, now, and where the
	// screen time ends (review: a timeline, not a percentage of the budget).
	import type { Today } from '../api.ts';
	import { hm, t } from '../i18n.svelte.ts';

	let { today, now = new Date() }: { today: Today; now?: Date } = $props();

	const pct = (d: Date) => ((d.getHours() * 60 + d.getMinutes()) / 1440) * 100;
	const spanPct = (s: string) => {
		const [h, m] = s.split(':').map(Number);
		return ((h * 60 + m) / 1440) * 100;
	};
	const sameDay = (iso?: string) => !!iso && new Date(iso).toDateString() === now.toDateString();

	let spans = $derived(
		today.windows_today.length > 0
			? today.windows_today.map((s) => ({ left: spanPct(s.from), width: spanPct(s.to) - spanPct(s.from) }))
			: today.window.has_windows
				? []
				: [{ left: 0, width: 100 }]
	);
	let ext = $derived(
		today.window_ext_until && sameDay(today.window_ext_until)
			? { left: pct(now), width: Math.max(0, pct(new Date(today.window_ext_until)) - pct(now)) }
			: null
	);
	let end = $derived(sameDay(today.ends_at) ? pct(new Date(today.ends_at!)) : null);
	let label = $derived(
		today.windows_today.length
			? t('daybar.label_windows', today.windows_today.map((s) => `${s.from}–${s.to}`).join(', '))
			: t('daybar.label_free')
	);
</script>

<div class="daybar" role="img" aria-label={label + (end !== null ? ' ' + t('ends.at', hm(today.ends_at!)) : '')}>
	<div class="track">
		{#each spans as s}<span class="allowed" style:left="{s.left}%" style:width="{s.width}%"></span>{/each}
		{#if ext}<span class="allowed ext" style:left="{ext.left}%" style:width="{ext.width}%"></span>{/if}
		<span class="now" style:left="{pct(now)}%"></span>
		{#if end !== null}<span class="end" style:left="{end}%"></span>{/if}
	</div>
	<div class="ticks" aria-hidden="true"><span>0</span><span>6</span><span>12</span><span>18</span><span>24</span></div>
</div>

<style>
	.daybar {
		margin: 0.6rem 0 0.2rem;
	}
	.track {
		position: relative;
		height: 0.7rem;
		border-radius: 99px;
		background: var(--line);
		overflow: visible;
	}
	.allowed {
		position: absolute;
		top: 0;
		bottom: 0;
		background: color-mix(in srgb, var(--brand) 45%, transparent);
		border-radius: 99px;
	}
	.ext {
		background: repeating-linear-gradient(
			45deg,
			color-mix(in srgb, var(--brand) 55%, transparent) 0 4px,
			transparent 4px 8px
		);
	}
	.now {
		position: absolute;
		top: -0.25rem;
		bottom: -0.25rem;
		width: 2px;
		margin-left: -1px;
		background: var(--fg);
		border-radius: 1px;
	}
	.end {
		position: absolute;
		top: -0.35rem;
		width: 0;
		height: 0;
		margin-left: -0.35rem;
		border-left: 0.35rem solid transparent;
		border-right: 0.35rem solid transparent;
		border-top: 0.45rem solid var(--bad);
	}
	.ticks {
		display: flex;
		justify-content: space-between;
		font-size: 0.7rem;
		color: var(--muted);
		margin-top: 0.15rem;
	}
</style>
