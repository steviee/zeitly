<script lang="ts">
	// The week's time windows. Editing picks days (Mo–Fr, Sa–So or single
	// days) and gives them the same windows (PWA spec 8.3).
	import { get, post, put, type Person, type PersonDetail, type Schedule, type Span } from '../../api.ts';
	import { t, weekdays, weekdaysShort } from '../../i18n.svelte.ts';
	import { toast, toastError } from '../../toast.svelte.ts';
	import Sheet from '../Sheet.svelte';
	import Icon from '../Icon.svelte';

	let { person }: { person: PersonDetail } = $props();

	const order = [1, 2, 3, 4, 5, 6, 0]; // Monday first
	let sched = $state<Schedule | null>(null);
	let others = $state<Person[]>([]);
	let editOpen = $state(false);
	let copyOpen = $state(false);
	let copyFrom = $state(0);

	interface Row {
		from: string;
		to: string;
		midnight: boolean;
	}
	let days = $state<number[]>([]);
	let rows = $state<Row[]>([]);
	let saving = $state(false);

	async function load() {
		try {
			sched = await get<Schedule>(`/persons/${person.id}/schedule`);
		} catch (e) {
			toastError(e);
		}
	}

	$effect(() => {
		person.id;
		load();
		get<Person[]>('/persons').then((ps) => (others = ps.filter((x) => x.id !== person.id)));
	});

	function edit(ds: number[]) {
		if (!sched) return;
		days = ds;
		const first = sched.days[ds[0]] ?? [];
		rows = first.map((s) => ({ from: s.from, to: s.to === '24:00' ? '' : s.to, midnight: s.to === '24:00' }));
		editOpen = true;
	}

	function toggleDay(d: number) {
		days = days.includes(d) ? days.filter((x) => x !== d) : [...days, d];
	}

	async function save() {
		if (!sched || days.length === 0) return;
		saving = true;
		const spans: Span[] = rows.map((r) => ({ from: r.from, to: r.midnight ? '24:00' : r.to }));
		const next = sched.days.map((s, i) => (days.includes(i) ? spans : s));
		try {
			sched = await put<Schedule>(`/persons/${person.id}/schedule`, { days: next });
			editOpen = false;
			toast(t('schedule.saved'));
		} catch (e) {
			toastError(e);
		} finally {
			saving = false;
		}
	}

	async function copy() {
		try {
			sched = await post<Schedule>(`/persons/${person.id}/schedule/copy`, { from: copyFrom });
			copyOpen = false;
			toast(t('schedule.copied'));
		} catch (e) {
			toastError(e);
		}
	}

	const label = (s: Span[]) =>
		s.length === 0 ? t('schedule.all_day') : s.map((x) => `${x.from}–${x.to === '24:00' ? t('schedule.midnight_short') : x.to}`).join(', ');
	const same = (a: Span[], b: Span[]) => JSON.stringify(a) === JSON.stringify(b);
</script>

<section class="card">
	<p class="hint">{t('schedule.intro')}</p>
	{#if sched}
		<ul class="list">
			{#each order as d (d)}
				<li>
					<span><strong>{weekdays()[d]}</strong><br /><span class="muted">{label(sched.days[d])}</span></span>
					<button class="ghost" onclick={() => edit([d])} aria-label={t('schedule.edit_day', weekdays()[d])}>{t('common.edit')}</button>
				</li>
			{/each}
		</ul>
		<div class="row">
			<button class="secondary" onclick={() => edit([1, 2, 3, 4, 5])}>{t('schedule.edit_weekdays')}</button>
			<button class="secondary" onclick={() => edit([6, 0])}>{t('schedule.edit_weekend')}</button>
			{#if others.length}
				<button class="ghost" onclick={() => ((copyFrom = others[0].id), (copyOpen = true))}>{t('schedule.copy')}</button>
			{/if}
		</div>
		{#if sched.days.every((s) => s.length === 0)}
			<p class="hint">{t('schedule.none')}</p>
		{:else if order.slice(0, 5).every((d) => same(sched!.days[d], sched!.days[1])) && same(sched.days[6], sched.days[0])}
			<p class="hint">{t('schedule.summary', label(sched.days[1]), label(sched.days[0]))}</p>
		{/if}
	{:else}
		<p class="muted">{t('common.loading')}</p>
	{/if}
</section>

<Sheet bind:open={editOpen} title={t('schedule.edit_title')}>
	<fieldset class="chips">
		<legend>{t('schedule.days')}</legend>
		{#each order as d (d)}
			<button type="button" class="chip" aria-pressed={days.includes(d)} onclick={() => toggleDay(d)}>{weekdaysShort()[d]}</button>
		{/each}
	</fieldset>

	{#if rows.length === 0}
		<p class="hint">{t('schedule.no_windows')}</p>
	{/if}
	{#each rows as r, i (i)}
		<div class="win">
			<label>{t('schedule.from')}<input type="time" bind:value={r.from} required /></label>
			<label>{t('schedule.to')}<input type="time" bind:value={r.to} disabled={r.midnight} required={!r.midnight} /></label>
			<button type="button" class="ghost icon-only" onclick={() => rows.splice(i, 1)} aria-label={t('schedule.remove_window')}><Icon name="x" /></button>
			<label class="check midnight"><input type="checkbox" bind:checked={r.midnight} /> <span>{t('schedule.until_midnight')}</span></label>
		</div>
	{/each}
	<p>
		<button type="button" class="secondary" onclick={() => rows.push({ from: '14:00', to: '20:00', midnight: false })}>
			<Icon name="plus" /> {t('schedule.add_window')}
		</button>
	</p>
	<div class="row">
		<button onclick={save} disabled={saving || days.length === 0}>{t('common.save')}</button>
		{#if rows.length}
			<button class="ghost" onclick={() => (rows = [])}>{t('schedule.clear')}</button>
		{/if}
	</div>
</Sheet>

<Sheet bind:open={copyOpen} title={t('schedule.copy')}>
	<label>
		{t('schedule.copy_from')}
		<select bind:value={copyFrom}>
			{#each others as o (o.id)}<option value={o.id}>{o.name}</option>{/each}
		</select>
	</label>
	<p class="hint">{t('schedule.copy_hint', person.name)}</p>
	<button onclick={copy}>{t('schedule.copy_do')}</button>
</Sheet>

<style>
	.chips {
		border: 0;
		padding: 0;
		margin: 0 0 1rem;
		display: grid;
		grid-template-columns: repeat(7, 1fr);
		gap: 0.3rem;
	}
	.chips legend {
		margin-bottom: 0.4rem;
		grid-column: 1 / -1;
	}
	.chip {
		background: var(--line);
		color: var(--fg);
		min-width: 0;
		padding: 0.4rem 0;
	}
	.chip[aria-pressed='true'] {
		background: var(--accent);
		color: var(--accent-fg);
	}
	.win {
		display: grid;
		grid-template-columns: 1fr 1fr auto;
		gap: 0.5rem;
		align-items: end;
		border-bottom: 1px solid var(--line);
		margin-bottom: 0.7rem;
	}
	.win label {
		margin: 0;
	}
	.win .midnight {
		grid-column: 1 / -1;
		margin-bottom: 0.6rem;
	}
	.row {
		margin-top: 0.6rem;
	}
</style>
