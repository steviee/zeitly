<script lang="ts">
	import { page } from '$app/state';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { ApiError, del, get, patch, post, type DeviceDetail, type Person } from '#lib/api.ts';
	import { ago, t, when } from '#lib/i18n.svelte.ts';
	import { live, loaded } from '#lib/state.svelte.ts';
	import { toast, toastError } from '#lib/toast.svelte.ts';
	import Icon from '#lib/components/Icon.svelte';
	import Sheet from '#lib/components/Sheet.svelte';

	let id = $derived(Number(page.params.id));
	let d = $state<DeviceDetail | null>(null);
	let persons = $state<Person[]>([]);
	let error = $state('');
	let removeOpen = $state(false);
	let newKid = $state<Record<number, string>>({});

	async function load() {
		try {
			[d, persons] = await Promise.all([get<DeviceDetail>(`/devices/${id}`), get<Person[]>('/persons')]);
			loaded();
			error = '';
		} catch (e) {
			if (e instanceof ApiError && e.status === 404) {
				goto(resolve('/devices'));
				return;
			}
			if (!d) error = (e as Error).message || t('app.unreachable');
		}
	}

	$effect(() => {
		live.tick;
		id;
		load();
	});

	async function change(body: object) {
		try {
			d = await patch<DeviceDetail>(`/devices/${id}`, body);
			toast(t('common.saved'));
		} catch (e) {
			toastError(e);
			load();
		}
	}

	function assign(uid: number, v: string) {
		if (v === 'new') {
			newKid[uid] = '';
			return;
		}
		delete newKid[uid];
		change({ accounts: [{ uid, person_id: v === '' ? null : Number(v) }] });
	}

	function createKid(uid: number) {
		const name = (newKid[uid] ?? '').trim();
		if (!name) return;
		delete newKid[uid];
		change({ accounts: [{ uid, new_person: name }] });
	}

	// A part's name, or its code when the catalog does not know it.
	const partName = (code: string) => (t('part.' + code) === 'part.' + code ? code : t('part.' + code));

	async function uninstall() {
		try {
			await post(`/devices/${id}/uninstall`);
			removeOpen = false;
			toast(t('device.uninstall_sent'));
			load();
		} catch (e) {
			toastError(e);
		}
	}

	async function forget() {
		try {
			await del(`/devices/${id}`);
			toast(t('device.forgotten'));
			goto(resolve('/devices'));
		} catch (e) {
			toastError(e);
		}
	}
</script>

<svelte:head><title>{d?.hostname ?? ''} · zeitly</title></svelte:head>

<a class="back" href={resolve('/devices')}><Icon name="back" size={18} /> {t('tab.devices')}</a>
{#if error}<p class="error">{error}</p>{/if}

{#if d}
	<h1>{d.hostname || d.ssh_host}</h1>

	<section class="card">
		<dl>
			<dt>{t('device.state')}</dt>
			<dd>
				{d.online ? t('devices.online') : d.last_seen ? t('devices.offline_since', ago(d.last_seen)) : t('devices.never')}
				{#if d.uninstall_pending}<br /><span class="warning">{t('devices.uninstalling')}</span>{/if}
			</dd>
			{#if d.ssh_host}
				<dt>{t('device.address')}</dt>
				<dd>{d.ssh_user}@{d.ssh_host}</dd>
			{/if}
			<dt>{t('device.version')}</dt>
			<dd>
				{d.agent_version || '–'}
				{#if d.packaged}<br /><span class="hint">{t('device.packaged')}</span>{/if}
			</dd>
		</dl>
		<label class="check">
			<input type="checkbox" checked={d.auto_updates} onchange={(e) => change({ auto_updates: e.currentTarget.checked })} />
			<span>{t('device.auto_updates')}<br /><span class="hint">{t('device.auto_updates_hint')}</span></span>
		</label>
	</section>

	{#if d.parts.length}
		<section class="card">
			<h2>{t('device.parts')}</h2>
			<ul class="list">
				{#each d.parts as p (p.part)}
					<li>
						<span>{partName(p.part)}{#if p.detail}<br /><span class="hint">{p.detail}</span>{/if}</span>
						<span class="part-{p.state}">{t('device.part.' + p.state)}</span>
					</li>
				{/each}
			</ul>
		</section>
	{/if}

	<section class="card">
		<h2>{t('device.accounts')}</h2>
		{#if d.accounts.length === 0}
			<p class="muted">{t('device.no_accounts')}</p>
		{/if}
		{#each d.accounts as a (a.uid)}
			<label>
				<span>{a.username} {#if !a.decided}<strong class="new">{t('device.new_account')}</strong>{/if}</span>
				<select
					value={a.uid in newKid ? 'new' : a.person_id == null ? '' : String(a.person_id)}
					onchange={(e) => assign(a.uid, e.currentTarget.value)}
				>
					<option value="">{t('device.unmanaged')}</option>
					{#each persons as p (p.id)}<option value={String(p.id)}>{p.name}</option>{/each}
					<option value="new">{t('device.new_kid')}</option>
				</select>
			</label>
			{#if a.uid in newKid}
				<form class="row newkid" onsubmit={(e) => (e.preventDefault(), createKid(a.uid))}>
					<input bind:value={newKid[a.uid]} placeholder={t('person.name')} aria-label={t('person.name')} required />
					<button>{t('common.add')}</button>
				</form>
			{/if}
		{/each}
	</section>

	{#if d.events.length}
		<section class="card">
			<h2>{t('device.events')}</h2>
			<ul class="list">
				{#each d.events.slice(0, 20) as e, i (i)}
					<li><span>{e.text}</span><span class="hint">{when(e.at)}</span></li>
				{/each}
			</ul>
		</section>
	{/if}

	<section class="card">
		<h2>{t('device.remove')}</h2>
		<p class="hint">{t('device.remove_hint')}</p>
		<button class="danger" onclick={() => (removeOpen = true)}>{t('device.remove')}</button>
	</section>

	<Sheet bind:open={removeOpen} title={t('device.remove')}>
		<p>{t('device.uninstall_text', d.hostname)}</p>
		{#if d.packaged}<p class="hint">{t('device.uninstall_packaged')}</p>{/if}
		<p><button class="danger" onclick={uninstall} disabled={d.uninstall_pending || !d.online}>{t('device.uninstall')}</button></p>
		<p class="hint">{t('device.forget_text')}</p>
		<button class="secondary" onclick={forget}>{t('device.forget')}</button>
	</Sheet>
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
	dl {
		display: grid;
		grid-template-columns: auto 1fr;
		gap: 0.3rem 1rem;
		margin: 0 0 1rem;
	}
	dt {
		color: var(--muted);
	}
	dd {
		margin: 0;
	}
	.new {
		color: var(--warn);
		font-size: 0.85rem;
	}
	.newkid {
		margin: -0.4rem 0 0.9rem;
	}
	.newkid input {
		flex: 1;
	}
	.part-error {
		color: var(--bad);
	}
	.part-repaired {
		color: var(--warn);
	}
	.part-ok {
		color: var(--ok);
	}
</style>
