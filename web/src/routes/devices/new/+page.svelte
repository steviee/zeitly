<script lang="ts">
	// Add a computer in three steps (PWA spec 4.3): connect over SSH,
	// choose whose accounts are whose, install and wait for the first report.
	import { onDestroy } from 'svelte';
	import { resolve } from '$app/paths';
	import { ApiError, get, post, type Device, type Person } from '#lib/api.ts';
	import { t } from '#lib/i18n.svelte.ts';
	import { session } from '#lib/state.svelte.ts';
	import { toastError } from '#lib/toast.svelte.ts';
	import Icon from '#lib/components/Icon.svelte';

	interface Wizard {
		id: string;
		host: string;
		user: string;
		hostname: string;
		missing?: string[];
		accounts?: { uid: number; username: string; suggest: string }[];
		device_id?: number;
		reported?: boolean;
		timed_out?: boolean;
		device?: Device;
	}

	let step = $state<1 | 2 | 3>(1);
	let host = $state('');
	let user = $state('root');
	let sudo = $state('');
	let sshKey = $state('');
	let error = $state('');
	let busy = $state(false);
	let wiz = $state<Wizard | null>(null);
	let persons = $state<Person[]>([]);
	// Per account: '' unmanaged, 'new' a new kid, or a kid's id.
	let choice = $state<Record<number, string>>({});
	let names = $state<Record<number, string>>({});
	let poll: ReturnType<typeof setInterval> | undefined;

	$effect(() => {
		get<{ ssh_key: string }>('/settings')
			.then((s) => (sshKey = s.ssh_key))
			.catch(() => {});
		get<Person[]>('/persons').then((p) => (persons = p));
	});

	onDestroy(() => clearInterval(poll));

	const msg = (e: unknown) => (e instanceof ApiError && e.message ? e.message : t('app.unreachable'));

	async function connect(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		error = '';
		try {
			wiz = await post<Wizard>('/wizard', { host: host.trim(), user: user.trim() || 'root', sudo_password: sudo || undefined });
			for (const a of wiz.accounts ?? []) {
				const match = persons.find((p) => p.name.toLowerCase() === a.suggest.toLowerCase());
				choice[a.uid] = match ? String(match.id) : 'new';
				names[a.uid] = a.suggest;
			}
			step = 2;
		} catch (err) {
			error = msg(err);
		} finally {
			busy = false;
		}
	}

	async function installNow() {
		if (!wiz) return;
		busy = true;
		error = '';
		const accounts = (wiz.accounts ?? [])
			.filter((a) => choice[a.uid] !== '')
			.map((a) =>
				choice[a.uid] === 'new' ? { uid: a.uid, new_person: names[a.uid].trim() } : { uid: a.uid, person_id: Number(choice[a.uid]) }
			);
		try {
			wiz = await post<Wizard>(`/wizard/${wiz.id}`, { accounts });
			step = 3;
			poll = setInterval(check, 2000);
		} catch (err) {
			error = msg(err);
		} finally {
			busy = false;
		}
	}

	async function check() {
		if (!wiz) return;
		try {
			wiz = await get<Wizard>(`/wizard/${wiz.id}`);
			if (wiz.reported || wiz.timed_out) clearInterval(poll);
		} catch (err) {
			clearInterval(poll);
			toastError(err);
		}
	}

	async function copyKey() {
		await copy(sshKey);
	}

	async function copy(text: string) {
		try {
			await navigator.clipboard.writeText(text);
		} catch {
			/* the text is selectable anyway */
		}
	}

	// A PC with the zeitly-agent package connects itself with a one-time
	// code (packages spec): show the command, then wait for the new device.
	let enroll = $state<{ code: string; command: string; expires_at: string } | null>(null);
	let enrolled = $state<Device | null>(null);
	let known = new Set<number>();

	async function showCommand() {
		busy = true;
		error = '';
		try {
			known = new Set((await get<Device[]>('/devices')).map((d) => d.id));
			enroll = await post('/devices/enroll', {});
			clearInterval(poll);
			poll = setInterval(waitEnrolled, 3000);
		} catch (err) {
			error = msg(err);
		} finally {
			busy = false;
		}
	}

	async function waitEnrolled() {
		try {
			const fresh = (await get<Device[]>('/devices')).find((d) => !known.has(d.id));
			if (fresh) {
				enrolled = fresh;
				clearInterval(poll);
			} else if (enroll && Date.parse(enroll.expires_at) < Date.now()) {
				clearInterval(poll);
			}
		} catch {
			/* try again on the next tick */
		}
	}
</script>

<svelte:head><title>{t('devices.add')} · zeitly</title></svelte:head>

<a class="back" href={resolve('/devices')}><Icon name="back" size={18} /> {t('tab.devices')}</a>
<h1>{t('devices.add')}</h1>
<ol class="steps" aria-label={t('wizard.steps')}>
	{#each [1, 2, 3] as s (s)}
		<li aria-current={step === s ? 'step' : undefined} class:done={step > s}>{t('wizard.step' + s)}</li>
	{/each}
</ol>

{#if error}<p class="error" role="alert">{error}</p>{/if}

{#if !session.me?.can_add_devices}
	<p class="warning">{t('devices.wizard_off')}</p>
{:else if step === 1}
	<form class="card" onsubmit={connect}>
		<p class="hint">{t('wizard.intro')}</p>
		{#if sshKey}
			<details>
				<summary>{t('wizard.key')}</summary>
				<p class="hint">{t('wizard.key_hint')}</p>
				<pre>{sshKey}</pre>
				<button type="button" class="secondary" onclick={copyKey}>{t('wizard.copy_key')}</button>
			</details>
		{/if}
		<label>{t('wizard.host')}<input bind:value={host} required autocapitalize="none" autocorrect="off" spellcheck="false" inputmode="url" placeholder="pc-kind.local" /></label>
		<label>{t('wizard.user')}<input bind:value={user} autocapitalize="none" autocorrect="off" spellcheck="false" /></label>
		<label>
			{t('wizard.sudo')}
			<input type="password" bind:value={sudo} autocomplete="off" />
			<span class="hint">{t('wizard.sudo_hint')}</span>
		</label>
		<button disabled={busy}>{busy ? t('wizard.connecting') : t('wizard.connect')}</button>
	</form>
	<section class="card" aria-live="polite">
		<h2>{t('enroll.title')}</h2>
		{#if enrolled}
			<p class="ok"><Icon name="check" /> {t('enroll.done', enrolled.hostname)}</p>
			<p class="hint">{t('enroll.assign')}</p>
			<a class="button" href={resolve('/devices/[id]', { id: String(enrolled.id) })}>{t('enroll.to_device')}</a>
		{:else if enroll}
			<p class="hint">{t('enroll.run')}</p>
			<pre>{enroll.command}</pre>
			<button type="button" class="secondary" onclick={() => copy(enroll?.command ?? '')}>{t('wizard.copy_key')}</button>
			<p class="hint" aria-busy="true">{t('enroll.waiting')}</p>
		{:else}
			<p class="hint">{t('enroll.intro')}</p>
			<button type="button" class="secondary" onclick={showCommand} disabled={busy}>{t('enroll.show')}</button>
		{/if}
	</section>
{:else if step === 2 && wiz}
	<section class="card">
		<h2>{wiz.hostname || wiz.host}</h2>
		{#if wiz.missing?.length}<p class="hint">{t('wizard.missing', wiz.missing.join(', '))}</p>{/if}
		<p class="hint">{t('wizard.accounts_hint')}</p>
		{#each wiz.accounts ?? [] as a (a.uid)}
			<label>
				{a.username}
				<select bind:value={choice[a.uid]}>
					<option value="">{t('device.unmanaged')}</option>
					{#each persons as p (p.id)}<option value={String(p.id)}>{p.name}</option>{/each}
					<option value="new">{t('device.new_kid')}</option>
				</select>
			</label>
			{#if choice[a.uid] === 'new'}
				<label class="indent">{t('person.name')}<input bind:value={names[a.uid]} required /></label>
			{/if}
		{:else}
			<p class="muted">{t('device.no_accounts')}</p>
		{/each}
		<button onclick={installNow} disabled={busy}>{busy ? t('wizard.installing') : t('wizard.install')}</button>
	</section>
{:else if step === 3 && wiz}
	<section class="card" aria-live="polite">
		{#if wiz.reported}
			<p class="ok"><Icon name="check" /> {t('wizard.done', wiz.hostname || wiz.host)}</p>
			<a class="button" href={resolve('/')}>{t('wizard.to_today')}</a>
		{:else if wiz.timed_out}
			<p class="warning">{t('wizard.timeout')}</p>
			{#if wiz.device_id}<a href={resolve('/devices/[id]', { id: String(wiz.device_id) })}>{t('common.details')}</a>{/if}
		{:else}
			<p aria-busy="true">{t('wizard.waiting')}</p>
		{/if}
	</section>
{/if}

<style>
	.back {
		display: inline-flex;
		align-items: center;
		gap: 0.2rem;
		text-decoration: none;
		min-height: 2.75rem;
	}
	.steps {
		display: flex;
		gap: 0.4rem;
		list-style: none;
		padding: 0;
		margin: 0 0 1rem;
		counter-reset: s;
		font-size: 0.85rem;
	}
	.steps li {
		flex: 1;
		color: var(--muted);
		border-top: 3px solid var(--line);
		padding-top: 0.3rem;
	}
	.steps li[aria-current],
	.steps li.done {
		border-color: var(--accent);
		color: var(--fg);
	}
	pre {
		white-space: pre-wrap;
		word-break: break-all;
		font-size: 0.78rem;
		background: var(--bg);
		padding: 0.5rem;
		border-radius: 8px;
	}
	details {
		margin-bottom: 1rem;
	}
	.indent {
		margin-left: 1rem;
	}
	.ok {
		color: var(--ok);
		display: flex;
		gap: 0.4rem;
		align-items: center;
		font-weight: 600;
	}
</style>
