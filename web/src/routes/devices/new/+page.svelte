<script lang="ts">
	// Add a computer: one command to paste on it, which installs the agent
	// from this server and connects it (one-command spec). Or over SSH in
	// three steps (PWA spec 4.3): connect, choose whose accounts are whose,
	// install and wait for the first report.
	import { onDestroy } from 'svelte';
	import { resolve } from '$app/paths';
	import { ApiError, get, post, type Device, type DeviceDetail, type Person } from '#lib/api.ts';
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
	let hostKeyChanged = $state(false);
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

	function submit(e: SubmitEvent) {
		e.preventDefault();
		connect(false);
	}

	// forget: the parent confirmed that the computer was reinstalled.
	async function connect(forget: boolean) {
		busy = true;
		error = '';
		hostKeyChanged = false;
		try {
			wiz = await post<Wizard>('/wizard', { host: host.trim(), user: user.trim() || 'root', sudo_password: sudo || undefined, forget_host_key: forget || undefined });
			for (const a of wiz.accounts ?? []) {
				const match = persons.find((p) => p.name.toLowerCase() === a.suggest.toLowerCase());
				choice[a.uid] = match ? String(match.id) : 'new';
				names[a.uid] = a.suggest;
			}
			step = 2;
			clearInterval(poll);
		} catch (err) {
			error = msg(err);
			hostKeyChanged = err instanceof ApiError && err.code === 'wizard_host_key';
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

	// Browsers offer navigator.clipboard only over HTTPS; at home the app
	// often runs over plain HTTP, where the old way still works.
	async function copy(text: string): Promise<boolean> {
		try {
			await navigator.clipboard.writeText(text);
			return true;
		} catch {
			const area = document.createElement('textarea');
			area.value = text;
			area.style.position = 'fixed';
			area.style.opacity = '0';
			document.body.append(area);
			area.select();
			const ok = document.execCommand('copy');
			area.remove();
			return ok; // if not: the text is selectable anyway
		}
	}

	// The command carries a one-time code; the server tells which computer
	// used it.
	let enroll = $state<{ code: string; command: string; package_command: string } | null>(null);
	let enrolled = $state<DeviceDetail | null>(null);
	let expired = $state(false);
	let copied = $state(false);

	async function newCommand() {
		error = '';
		expired = copied = false;
		try {
			enroll = await post('/devices/enroll', {});
			clearInterval(poll);
			poll = setInterval(waitEnrolled, 3000);
		} catch (err) {
			error = msg(err);
		}
	}

	async function waitEnrolled() {
		if (!enroll) return;
		try {
			const s = await get<{ state: string; device_id?: number }>(`/devices/enroll/${enroll.code}`);
			if (s.state === 'connected') {
				clearInterval(poll);
				enrolled = await get<DeviceDetail>(`/devices/${s.device_id}`);
			} else if (s.state === 'expired') {
				clearInterval(poll);
				expired = true;
			}
		} catch {
			/* try again on the next tick */
		}
	}

	async function copyCommand() {
		copied = await copy(enroll?.command ?? '');
	}

	let asked = false;
	$effect(() => {
		if (session.me?.can_add_devices && !asked) {
			asked = true;
			newCommand();
		}
	});
</script>

<svelte:head><title>{t('devices.add')} · zeitly</title></svelte:head>

<a class="back" href={resolve('/devices')}><Icon name="back" size={18} /> {t('tab.devices')}</a>
<h1>{t('devices.add')}</h1>
{#if step > 1}
	<ol class="steps" aria-label={t('wizard.steps')}>
		{#each [1, 2, 3] as s (s)}
			<li aria-current={step === s ? 'step' : undefined} class:done={step > s}>{t('wizard.step' + s)}</li>
		{/each}
	</ol>
{/if}

{#if error}<p class="error" role="alert">{error}</p>{/if}

{#if !session.me?.can_add_devices}
	<p class="warning">{t('devices.wizard_off')}</p>
{:else if step === 1}
	<section class="card" aria-live="polite">
		{#if enrolled}
			<p class="ok"><Icon name="check" /> {t('enroll.done', enrolled.hostname)}</p>
			{#if enrolled.accounts.some((a) => !a.decided)}
				<p class="hint">{t('enroll.assign')}</p>
				<a class="button" href={resolve('/devices/[id]', { id: String(enrolled.id) })}>{t('enroll.to_device')}</a>
			{:else}
				<p class="hint">{t('enroll.kept')}</p>
				<a class="button" href={resolve('/devices/[id]', { id: String(enrolled.id) })}>{t('common.details')}</a>
			{/if}
		{:else if expired}
			<p class="warning">{t('enroll.expired')}</p>
			<button type="button" onclick={newCommand}>{t('enroll.new')}</button>
		{:else if enroll}
			<ol class="todo">
				<li>{t('enroll.step_open')}</li>
				<li>{t('enroll.step_paste')}</li>
				<li>{t('enroll.step_password')}</li>
			</ol>
			<pre data-testid="command">{enroll.command}</pre>
			<button type="button" onclick={copyCommand}>{copied ? t('enroll.copied') : t('enroll.copy')}</button>
			<p class="hint">{t('enroll.hint')}</p>
			<p class="hint" aria-busy="true">{t('enroll.waiting')}</p>
		{/if}
	</section>
	{#if !enrolled}
		<details class="card">
			<summary>{t('wizard.title')}</summary>
			<form onsubmit={submit}>
				<p class="hint">{t('wizard.intro')}</p>
				<label>{t('wizard.host')}<input bind:value={host} required autocapitalize="none" autocorrect="off" spellcheck="false" inputmode="url" placeholder="pc-kind.local" /></label>
				<label>{t('wizard.user')}<input bind:value={user} autocapitalize="none" autocorrect="off" spellcheck="false" /></label>
				<label>
					{t('wizard.sudo')}
					<input type="password" bind:value={sudo} autocomplete="off" />
					<span class="hint">{t('wizard.sudo_hint')}</span>
				</label>
				{#if sshKey}
					<details>
						<summary>{t('wizard.key')}</summary>
						<p class="hint">{t('wizard.key_hint')}</p>
						<pre>{sshKey}</pre>
						<button type="button" class="secondary" onclick={copyKey}>{t('wizard.copy_key')}</button>
					</details>
				{/if}
				{#if hostKeyChanged}
					<p class="warning">{t('wizard.reinstalled_hint')}</p>
					<button type="button" onclick={() => connect(true)} disabled={busy}>{t('wizard.reinstalled')}</button>
				{:else}
					<button disabled={busy}>{busy ? t('wizard.connecting') : t('wizard.connect')}</button>
				{/if}
			</form>
		</details>
		{#if enroll && !expired}
			<details class="card">
				<summary>{t('enroll.package')}</summary>
				<p class="hint">{t('enroll.package_hint')}</p>
				<pre>{enroll.package_command}</pre>
				<button type="button" class="secondary" onclick={() => copy(enroll?.package_command ?? '')}>{t('wizard.copy_key')}</button>
			</details>
		{/if}
	{/if}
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
	details.card > form {
		margin-top: 0.75rem;
	}
	.todo {
		margin: 0 0 0.75rem;
		padding-left: 1.2rem;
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
