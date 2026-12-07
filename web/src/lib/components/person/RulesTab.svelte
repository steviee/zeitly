<script lang="ts">
	// A kid's rules, accounts and removal.
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { del, patch, type PersonDetail, type Rules } from '../../api.ts';
	import { t } from '../../i18n.svelte.ts';
	import { toast, toastError } from '../../toast.svelte.ts';
	import Sheet from '../Sheet.svelte';
	import Icon from '../Icon.svelte';

	let { person, changed }: { person: PersonDetail; changed: () => void } = $props();

	// A copy to edit; it follows the server until the form is touched.
	let form = $state<Required<Omit<Rules, 'budget_min'>> & { limit: boolean; budget: number }>(fromPerson());
	let dirty = $state(false);
	let saving = $state(false);
	let deleteOpen = $state(false);

	function fromPerson() {
		const r = person.rules;
		return {
			name: person.name,
			limit: r.budget_min != null,
			budget: r.budget_min ?? 120,
			reset: r.reset ?? '04:00',
			net_lock: r.net_lock ?? false,
			no_admin: r.no_admin ?? false,
			updates_allowed: r.updates_allowed ?? false,
			net_grace_min: r.net_grace_min ?? 10,
			net_countdown_min: r.net_countdown_min ?? 30,
			request_daily_max: r.request_daily_max ?? 0,
			request_cooldown_min: r.request_cooldown_min ?? 0
		};
	}

	$effect(() => {
		person.rules;
		if (!dirty) form = fromPerson();
	});

	async function save(e: SubmitEvent) {
		e.preventDefault();
		saving = true;
		const { limit, budget, ...rest } = form;
		try {
			await patch(`/persons/${person.id}`, { ...rest, budget_min: limit ? budget : null });
			dirty = false;
			toast(t('rules.saved'));
			changed();
		} catch (err) {
			toastError(err);
		} finally {
			saving = false;
		}
	}

	async function remove() {
		try {
			await del(`/persons/${person.id}`);
			toast(t('rules.deleted', person.name));
			goto(resolve('/'));
		} catch (err) {
			toastError(err);
		}
	}
</script>

<form class="card" onsubmit={save} oninput={() => (dirty = true)}>
	<label>{t('person.name')}<input bind:value={form.name} required maxlength="40" /></label>

	<h2>{t('rules.time')}</h2>
	<label class="check">
		<input type="checkbox" bind:checked={form.limit} onchange={() => (dirty = true)} />
		<span>{t('rules.limit')}</span>
	</label>
	{#if form.limit}
		<label>
			{t('rules.budget')}
			<input type="number" min="0" max="1440" step="5" bind:value={form.budget} required />
		</label>
	{/if}
	<label>
		{t('rules.reset')}
		<input type="time" bind:value={form.reset} required />
		<span class="hint">{t('rules.reset_hint')}</span>
	</label>

	<h2>{t('rules.requests')}</h2>
	<label>
		{t('rules.request_max')}
		<input type="number" min="0" max="20" bind:value={form.request_daily_max} />
		<span class="hint">{t('rules.request_max_hint')}</span>
	</label>
	<label>
		{t('rules.request_cooldown')}
		<input type="number" min="0" max="240" bind:value={form.request_cooldown_min} />
	</label>

	<h2>{t('rules.network')}</h2>
	<label class="check">
		<input type="checkbox" bind:checked={form.net_lock} onchange={() => (dirty = true)} />
		<span>{t('rules.net_lock')}<br /><span class="hint">{t('rules.net_lock_hint')}</span></span>
	</label>
	{#if form.net_lock}
		<label>{t('rules.net_grace')}<input type="number" min="0" max="120" bind:value={form.net_grace_min} /></label>
		<label>{t('rules.net_countdown')}<input type="number" min="1" max="240" bind:value={form.net_countdown_min} /></label>
	{/if}

	<h2>{t('rules.computer')}</h2>
	<label class="check">
		<input type="checkbox" bind:checked={form.no_admin} onchange={() => (dirty = true)} />
		<span>{t('rules.no_admin')}<br /><span class="hint">{t('rules.no_admin_hint')}</span></span>
	</label>
	<label class="check">
		<input type="checkbox" bind:checked={form.updates_allowed} onchange={() => (dirty = true)} />
		<span>{t('rules.updates')}<br /><span class="hint">{t('rules.updates_hint')}</span></span>
	</label>

	<div class="row savebar" class:dirty>
		<button disabled={saving || !dirty}>{t('common.save')}</button>
		{#if dirty}<button type="button" class="ghost" onclick={() => ((dirty = false), (form = fromPerson()))}>{t('common.cancel')}</button>{/if}
	</div>
</form>

<section class="card">
	<h2>{t('rules.accounts')}</h2>
	{#if person.account_list.length}
		<ul class="list">
			{#each person.account_list as a (a.device_id + ':' + a.uid)}
				<li>
					<a class="row-link" href={resolve('/devices/[id]', { id: String(a.device_id) })}>
						<span>{a.username}<br /><span class="muted">{a.device}</span></span>
						<Icon name="chevron" />
					</a>
				</li>
			{/each}
		</ul>
	{:else}
		<p class="muted">{t('rules.no_accounts')}</p>
	{/if}
	<p class="hint">{t('rules.accounts_hint')}</p>
</section>

<section class="card">
	<h2>{t('rules.delete')}</h2>
	<p class="hint">{t('rules.delete_hint', person.name)}</p>
	<button class="danger" onclick={() => (deleteOpen = true)}>{t('rules.delete_do', person.name)}</button>
</section>

<Sheet bind:open={deleteOpen} title={t('rules.delete')}>
	<p>{t('rules.delete_confirm', person.name)}</p>
	<div class="row">
		<button class="danger" onclick={remove}>{t('rules.delete_do', person.name)}</button>
		<button class="secondary" onclick={() => (deleteOpen = false)}>{t('common.cancel')}</button>
	</div>
</Sheet>

<style>
	.savebar.dirty {
		position: sticky;
		bottom: calc(4.4rem + env(safe-area-inset-bottom));
		background: var(--card);
		margin: 0 -1rem -0.9rem;
		padding: 0.6rem 1rem;
		border-top: 1px solid var(--line);
		border-radius: 0 0 14px 14px;
		z-index: 5;
	}
	@media (min-width: 52rem) {
		.savebar.dirty {
			bottom: 0;
		}
	}
</style>
