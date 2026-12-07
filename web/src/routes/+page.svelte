<script lang="ts">
	// "Heute": open requests first, then one card per kid (PWA spec 4).
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { get, post, type Overview, type PersonDetail } from '#lib/api.ts';
	import { ago, t } from '#lib/i18n.svelte.ts';
	import { live, loaded, session } from '#lib/state.svelte.ts';
	import { toastError } from '#lib/toast.svelte.ts';
	import PersonCard from '#lib/components/PersonCard.svelte';
	import RequestCard from '#lib/components/RequestCard.svelte';
	import SetupCard from '#lib/components/SetupCard.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Sheet from '#lib/components/Sheet.svelte';

	let data = $state<Overview | null>(null);
	let error = $state('');
	let now = $state(new Date());
	let addOpen = $state(false);
	let newName = $state('');

	async function load() {
		try {
			data = await get<Overview>('/overview');
			loaded();
			error = '';
		} catch (e) {
			if (!data) error = (e as Error).message || t('app.unreachable');
		}
	}

	$effect(() => {
		live.tick;
		load();
	});

	onMount(() => {
		const id = setInterval(() => (now = new Date()), 30000);
		return () => clearInterval(id);
	});

	async function addKid(e: SubmitEvent) {
		e.preventDefault();
		try {
			await post<PersonDetail>('/persons', { name: newName.trim() });
			newName = '';
			addOpen = false;
			load();
		} catch (err) {
			toastError(err);
		}
	}
</script>

<svelte:head><title>{t('tab.today')} · zeitly</title></svelte:head>

<h1>{t('today.title')}</h1>

{#if error}<p class="error">{error}</p>{/if}

<SetupCard />

{#if data}
	{#if data.requests.length}
		<h2>{t('today.requests')}</h2>
		{#each data.requests as req (req.id)}
			<RequestCard {req} done={load} />
		{/each}
	{/if}

	{#each data.persons as person (person.id)}
		<PersonCard {person} {now} changed={load} />
	{:else}
		<div class="card empty">
			<h2>{t('today.empty_title')}</h2>
			<p>{t('today.empty_text')}</p>
			<div class="row">
				{#if session.me?.can_add_devices}
					<a class="button" href={resolve('/devices/new')}><Icon name="plus" /> {t('devices.add')}</a>
				{/if}
				<button class="secondary" onclick={() => (addOpen = true)}>{t('today.add_kid')}</button>
			</div>
		</div>
	{/each}

	{#if data.problems.length}
		<h2>{t('today.problems')}</h2>
		<ul class="list card">
			{#each data.problems as d (d.id)}
				<li>
					<a class="row-link" href={resolve('/devices/[id]', { id: String(d.id) })}>
						<Icon name="alert" label={t('today.problem')} />
						<span>
							<strong>{d.hostname}</strong><br />
							<span class="muted">
								{d.online ? t('devices.part_error') : d.last_seen ? t('devices.offline_since', ago(d.last_seen, now)) : t('devices.never')}
							</span>
						</span>
						<Icon name="chevron" />
					</a>
				</li>
			{/each}
		</ul>
	{/if}

	{#if data.persons.length}
		<p><button class="secondary" onclick={() => (addOpen = true)}><Icon name="plus" /> {t('today.add_kid')}</button></p>
	{/if}
{:else if !error}
	<p class="muted" aria-busy="true">{t('common.loading')}</p>
{/if}

<Sheet bind:open={addOpen} title={t('today.add_kid')}>
	<form onsubmit={addKid}>
		<label>{t('person.name')}<input bind:value={newName} required maxlength="40" autocomplete="off" /></label>
		<p class="hint">{t('today.add_kid_hint')}</p>
		<button disabled={!newName.trim()}>{t('common.add')}</button>
	</form>
</Sheet>

<style>
	.empty h2 {
		margin-top: 0;
	}
</style>
