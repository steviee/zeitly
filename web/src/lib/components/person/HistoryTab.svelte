<script lang="ts">
	// Minutes per day (7 or 30 days) and the most used apps.
	import { get, type PersonDetail, type Usage } from '../../api.ts';
	import { dur, locale, t } from '../../i18n.svelte.ts';
	import { live } from '../../state.svelte.ts';

	let { person }: { person: PersonDetail } = $props();
	let range = $state(7);
	let usage = $state<Usage | null>(null);

	$effect(() => {
		live.tick;
		get<Usage>(`/persons/${person.id}/usage?days=${range}`)
			.then((u) => (usage = u))
			.catch(() => (usage = { days: [], apps: [] }));
	});

	let max = $derived(Math.max(60, ...(usage?.days.map((d) => d.minutes) ?? [0])));
	let total = $derived(usage?.days.reduce((a, d) => a + d.minutes, 0) ?? 0);
	let avg = $derived(usage && usage.days.length ? Math.round(total / usage.days.length) : 0);
	const dayLabel = (s: string) =>
		new Date(s).toLocaleDateString(locale(), range === 7 ? { weekday: 'short' } : { day: 'numeric' });
	const fullLabel = (s: string) => new Date(s).toLocaleDateString(locale(), { weekday: 'long', day: 'numeric', month: 'long' });
</script>

<section class="card">
	<div class="head">
		<h2>{t('history.title')}</h2>
		<select bind:value={range} aria-label={t('history.range')}>
			<option value={7}>{t('history.7')}</option>
			<option value={30}>{t('history.30')}</option>
		</select>
	</div>
	{#if usage}
		<p class="hint">{t('history.avg', dur(avg))}</p>
		<div class="bars" class:dense={range > 7} role="list">
			{#each usage.days as d (d.start)}
				<div class="bar" role="listitem" title={fullLabel(d.start) + ': ' + dur(d.minutes)}>
					<span class="sr-only">{fullLabel(d.start)}: {dur(d.minutes)}</span>
					<div class="fill" style:height="{(d.minutes / max) * 100}%"></div>
					<small aria-hidden="true">{dayLabel(d.start)}</small>
				</div>
			{/each}
		</div>
	{:else}
		<p class="muted">{t('common.loading')}</p>
	{/if}
</section>

{#if usage?.apps.length}
	<section class="card">
		<h2>{t('history.apps')}</h2>
		<ul class="list">
			{#each usage.apps as a (a.key)}
				<li><span>{a.name}</span><span class="muted">{dur(a.minutes)}</span></li>
			{/each}
		</ul>
	</section>
{/if}

<style>
	.head {
		display: flex;
		justify-content: space-between;
		align-items: center;
	}
	.head h2 {
		margin: 0;
	}
	.bars {
		display: flex;
		align-items: stretch;
		gap: 4px;
		height: 9rem;
		margin-top: 0.6rem;
	}
	.bar {
		flex: 1;
		display: flex;
		flex-direction: column;
		justify-content: flex-end;
		align-items: center;
		gap: 2px;
		min-width: 0;
	}
	.fill {
		width: 100%;
		background: var(--accent);
		border-radius: 4px 4px 0 0;
		min-height: 1px;
	}
	small {
		color: var(--muted);
		font-size: 0.72rem;
		white-space: nowrap;
	}
	.dense small {
		font-size: 0.6rem;
	}
	.dense .bar:nth-child(odd) small {
		visibility: hidden;
	}
</style>
