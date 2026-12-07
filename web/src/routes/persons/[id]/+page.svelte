<script lang="ts">
	// One kid: Heute (with the day's chronicle), Zeitplan, Verlauf, Regeln.
	import { page } from '$app/state';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { ApiError, get, type PersonDetail } from '#lib/api.ts';
	import { t } from '#lib/i18n.svelte.ts';
	import { live, loaded } from '#lib/state.svelte.ts';
	import Icon from '#lib/components/Icon.svelte';
	import TodayTab from '#lib/components/person/TodayTab.svelte';
	import ScheduleTab from '#lib/components/person/ScheduleTab.svelte';
	import HistoryTab from '#lib/components/person/HistoryTab.svelte';
	import RulesTab from '#lib/components/person/RulesTab.svelte';

	const tabs = ['today', 'schedule', 'history', 'rules'] as const;
	type Tab = (typeof tabs)[number];

	let id = $derived(Number(page.params.id));
	let tab = $derived<Tab>((tabs as readonly string[]).includes(page.url.hash.slice(1)) ? (page.url.hash.slice(1) as Tab) : 'today');
	let p = $state<PersonDetail | null>(null);
	let error = $state('');

	async function load() {
		try {
			p = await get<PersonDetail>(`/persons/${id}`);
			loaded();
			error = '';
		} catch (e) {
			if (e instanceof ApiError && e.status === 404) {
				goto(resolve('/'));
				return;
			}
			if (!p) error = (e as Error).message || t('app.unreachable');
		}
	}

	$effect(() => {
		live.tick;
		id;
		load();
	});
</script>

<svelte:head><title>{p?.name ?? ''} · zeitly</title></svelte:head>

<a class="back" href={resolve('/')}><Icon name="back" size={18} /> {t('tab.today')}</a>

{#if error}<p class="error">{error}</p>{/if}

{#if p}
	<h1>{p.name}</h1>
	<nav class="seg" aria-label={t('person.sections')}>
		{#each tabs as k (k)}
			<a href={'#' + k} aria-current={tab === k ? 'page' : undefined}>{t('person.tab.' + k)}</a>
		{/each}
	</nav>

	{#if tab === 'today'}
		<TodayTab person={p} changed={load} />
	{:else if tab === 'schedule'}
		<ScheduleTab person={p} />
	{:else if tab === 'history'}
		<HistoryTab person={p} />
	{:else}
		<RulesTab person={p} changed={load} />
	{/if}
{:else if !error}
	<p class="muted">{t('common.loading')}</p>
{/if}

<style>
	.back {
		display: inline-flex;
		align-items: center;
		gap: 0.2rem;
		text-decoration: none;
		min-height: 2.75rem;
	}
	.seg {
		display: grid;
		grid-template-columns: repeat(4, 1fr);
		background: var(--line);
		border-radius: 12px;
		padding: 3px;
		margin: 0 0 1rem;
	}
	.seg a {
		text-align: center;
		padding: 0.5rem 0.2rem;
		border-radius: 9px;
		color: var(--fg);
		text-decoration: none;
		font-size: 0.92rem;
	}
	.seg a[aria-current='page'] {
		background: var(--card);
		font-weight: 600;
		box-shadow: 0 1px 3px rgb(0 0 0 / 0.12);
	}
</style>
