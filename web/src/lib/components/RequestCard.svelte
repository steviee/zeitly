<script lang="ts">
	// An open request with big answer buttons. The asked minutes come first.
	import type { Request } from '../api.ts';
	import { decide } from '../actions.ts';
	import { ago, dur, t } from '../i18n.svelte.ts';

	let { req, done }: { req: Request; done: () => void } = $props();
	let busy = $state(false);
	let choices = $derived([...new Set([req.minutes, 15, 30, 60])].filter((m) => m > 0 && m <= 600).sort((a, b) => a - b));

	async function answer(approve: boolean, minutes: number) {
		busy = true;
		await decide(req.id, req.person, approve, minutes, done);
		busy = false;
	}
</script>

<article class="card request">
	<p class="who"><strong>{t('request.asks', req.person, dur(req.minutes))}</strong></p>
	{#if req.reason}<p class="reason">{t('common.quote', req.reason)}</p>{/if}
	<p class="meta muted">{req.device} · {ago(req.created_at)}</p>
	<div class="answers">
		{#each choices as m}
			<button class:asked={m === req.minutes} disabled={busy} onclick={() => answer(true, m)}>+{m}</button>
		{/each}
		<button class="secondary" disabled={busy} onclick={() => answer(false, 0)}>{t('request.no')}</button>
	</div>
</article>

<style>
	.request {
		border-left: 4px solid var(--brand);
	}
	.who,
	.reason,
	.meta {
		margin: 0 0 0.25rem;
	}
	.reason {
		font-style: italic;
	}
	.meta {
		font-size: 0.85rem;
	}
	.answers {
		display: flex;
		flex-wrap: wrap;
		gap: 0.5rem;
		margin-top: 0.6rem;
	}
	.answers button {
		flex: 1 1 3.5rem;
		min-height: 2.75rem;
	}
	.answers button:not(.asked):not(.secondary) {
		background: transparent;
		color: var(--accent);
		box-shadow: inset 0 0 0 2px var(--accent);
	}
</style>
