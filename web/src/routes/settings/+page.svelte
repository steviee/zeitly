<script lang="ts">
	// Konto, Familie, Benachrichtigungen, Erweitert (PWA spec 4.5).
	import { del, get, patch, post } from '#lib/api.ts';
	import { i18n, setLang, t, when, type Lang } from '#lib/i18n.svelte.ts';
	import { disconnectLive, session } from '#lib/state.svelte.ts';
	import { toast, toastError } from '#lib/toast.svelte.ts';
	import SetupCard from '#lib/components/SetupCard.svelte';
	import Sheet from '#lib/components/Sheet.svelte';
	import Icon from '#lib/components/Icon.svelte';

	interface Settings {
		ntfy_url: string;
		ntfy_topic: string;
		ntfy_token_set: boolean;
		public_url: string;
		language: string;
		languages: string[];
		ssh_key: string;
	}
	interface Parent {
		id: number;
		name: string;
		self: boolean;
	}
	interface AppRule {
		id?: number;
		key: string;
		name: string;
		scope_prefix?: string;
		cmdline_regex: string;
	}
	interface SessionInfo {
		id: number;
		created: string;
		last_seen: string;
		expires: string;
		user_agent: string;
		current: boolean;
	}

	let settings = $state<Settings | null>(null);
	let ntfyToken = $state('');
	let parents = $state<Parent[]>([]);
	let rules = $state<{ built_in: AppRule[]; custom: AppRule[] }>({ built_in: [], custom: [] });
	let sessions = $state<SessionInfo[]>([]);
	let parentOpen = $state(false);
	let ruleOpen = $state(false);
	let newParent = $state({ name: '', password: '' });
	let newRule = $state<AppRule>({ key: '', name: '', scope_prefix: '', cmdline_regex: '' });

	async function load() {
		try {
			[settings, parents, rules, sessions] = await Promise.all([
				get<Settings>('/settings'),
				get<Parent[]>('/parents'),
				get<{ built_in: AppRule[]; custom: AppRule[] }>('/app-rules'),
				get<SessionInfo[]>('/sessions')
			]);
		} catch (e) {
			toastError(e);
		}
	}
	$effect(() => {
		load();
	});

	async function language(l: Lang) {
		setLang(l);
		try {
			await patch('/me', { language: l });
			if (session.me) session.me.language = l;
		} catch (e) {
			toastError(e);
		}
	}

	async function logout() {
		try {
			await post('/auth/logout');
		} catch {
			/* signed out locally anyway */
		}
		disconnectLive();
		session.signedIn = false;
		session.me = null;
	}

	async function saveNotify(e: SubmitEvent) {
		e.preventDefault();
		if (!settings) return;
		const body: Record<string, string> = {
			ntfy_url: settings.ntfy_url,
			ntfy_topic: settings.ntfy_topic,
			public_url: settings.public_url,
			language: settings.language
		};
		if (ntfyToken) body.ntfy_token = ntfyToken;
		try {
			settings = await patch<Settings>('/settings', body);
			ntfyToken = '';
			toast(t('common.saved'));
		} catch (err) {
			toastError(err);
		}
	}

	async function removeToken() {
		try {
			settings = await patch<Settings>('/settings', { ntfy_token: '' });
			toast(t('common.saved'));
		} catch (err) {
			toastError(err);
		}
	}

	async function addParent(e: SubmitEvent) {
		e.preventDefault();
		try {
			await post('/parents', newParent);
			newParent = { name: '', password: '' };
			parentOpen = false;
			load();
		} catch (err) {
			toastError(err);
		}
	}

	async function removeParent(p: Parent) {
		if (!confirm(t('settings.parent_remove_confirm', p.name))) return;
		try {
			await del(`/parents/${p.id}`);
			load();
		} catch (err) {
			toastError(err);
		}
	}

	async function addRule(e: SubmitEvent) {
		e.preventDefault();
		try {
			await post('/app-rules', { ...newRule, scope_prefix: newRule.scope_prefix || undefined });
			newRule = { key: '', name: '', scope_prefix: '', cmdline_regex: '' };
			ruleOpen = false;
			load();
		} catch (err) {
			toastError(err);
		}
	}

	async function removeRule(r: AppRule) {
		try {
			await del(`/app-rules/${r.id}`);
			load();
		} catch (err) {
			toastError(err);
		}
	}

	async function endSession(s: SessionInfo) {
		try {
			await del(`/sessions/${s.id}`);
			if (s.current) {
				disconnectLive();
				session.signedIn = false;
				return;
			}
			load();
		} catch (err) {
			toastError(err);
		}
	}

	// "Firefox auf Linux" from a user agent; good enough to tell them apart.
	function device(ua: string): string {
		const browser = /Edg\//.test(ua) ? 'Edge' : /Firefox\//.test(ua) ? 'Firefox' : /Chrome\//.test(ua) ? 'Chrome' : /Safari\//.test(ua) ? 'Safari' : '';
		const os = /iPhone/.test(ua) ? 'iPhone' : /iPad/.test(ua) ? 'iPad' : /Android/.test(ua) ? 'Android' : /Mac OS X/.test(ua) ? 'macOS' : /Windows/.test(ua) ? 'Windows' : /Linux/.test(ua) ? 'Linux' : '';
		return browser && os ? t('settings.browser_on', browser, os) : browser || os || t('settings.browser_unknown');
	}
</script>

<svelte:head><title>{t('tab.settings')} · zeitly</title></svelte:head>

<h1>{t('tab.settings')}</h1>

<section class="card">
	<h2>{t('settings.account')}</h2>
	<p>{t('settings.signed_in_as', session.me?.name ?? '')}</p>
	<label>
		{t('settings.language')}
		<select value={i18n.lang} onchange={(e) => language(e.currentTarget.value as Lang)}>
			<option value="de">Deutsch</option>
			<option value="en">English</option>
		</select>
	</label>
	<button class="secondary" onclick={logout}>{t('settings.logout')}</button>
</section>

<SetupCard inSettings />

<section class="card">
	<h2>{t('settings.family')}</h2>
	<p class="hint">{t('settings.family_hint')}</p>
	<ul class="list">
		{#each parents as p (p.id)}
			<li>
				<span>{p.name} {#if p.self}<span class="muted">({t('settings.you')})</span>{/if}</span>
				{#if !p.self}
					<button class="ghost" onclick={() => removeParent(p)}>{t('common.remove')}</button>
				{/if}
			</li>
		{/each}
	</ul>
	<button class="secondary" onclick={() => (parentOpen = true)}><Icon name="plus" /> {t('settings.parent_add')}</button>
</section>

{#if settings}
	<form class="card" onsubmit={saveNotify}>
		<h2>{t('settings.notify')}</h2>
		<p class="hint">{t('settings.notify_hint')}</p>
		<label>{t('settings.ntfy_url')}<input type="url" bind:value={settings.ntfy_url} placeholder="https://ntfy.sh" /></label>
		<label>{t('settings.ntfy_topic')}<input bind:value={settings.ntfy_topic} autocapitalize="none" /></label>
		<label>
			{t('settings.ntfy_token')}
			<input type="password" bind:value={ntfyToken} autocomplete="off" placeholder={settings.ntfy_token_set ? t('settings.token_set') : ''} />
		</label>
		{#if settings.ntfy_token_set}
			<p><button type="button" class="link" onclick={removeToken}>{t('settings.token_remove')}</button></p>
		{/if}
		<label>
			{t('settings.notify_language')}
			<select bind:value={settings.language}>
				{#each settings.languages as l (l)}<option value={l}>{l === 'de' ? 'Deutsch' : l === 'en' ? 'English' : l}</option>{/each}
			</select>
		</label>
		<label>
			{t('settings.public_url')}
			<input type="url" bind:value={settings.public_url} placeholder="https://zeitly.example.org" />
			<span class="hint">{t('settings.public_url_hint')}</span>
		</label>
		<button>{t('common.save')}</button>
	</form>
{/if}

<section class="card">
	<h2>{t('settings.sessions')}</h2>
	<ul class="list">
		{#each sessions as s (s.id)}
			<li>
				<span>
					{device(s.user_agent)}
					{#if s.current}<strong>· {t('settings.this_browser')}</strong>{/if}
					<br /><span class="hint">{t('settings.last_used', when(s.last_seen))}</span>
				</span>
				<button class="ghost" onclick={() => endSession(s)}>{t('settings.sign_out')}</button>
			</li>
		{/each}
	</ul>
</section>

<details class="card">
	<summary><strong>{t('settings.advanced')}</strong></summary>
	<h2>{t('settings.app_rules')}</h2>
	<p class="hint">{t('settings.app_rules_hint')}</p>
	<ul class="list">
		{#each rules.custom as r (r.id)}
			<li>
				<span>{r.name} <code>{r.cmdline_regex}</code></span>
				<button class="ghost" onclick={() => removeRule(r)}>{t('common.remove')}</button>
			</li>
		{/each}
	</ul>
	<button class="secondary" onclick={() => (ruleOpen = true)}><Icon name="plus" /> {t('settings.rule_add')}</button>
	<details>
		<summary>{t('settings.rules_built_in', rules.built_in.length)}</summary>
		<ul class="list">
			{#each rules.built_in as r (r.key)}<li><span>{r.name}</span><code>{r.key}</code></li>{/each}
		</ul>
	</details>
	{#if settings?.ssh_key}
		<h2>{t('wizard.key')}</h2>
		<pre>{settings.ssh_key}</pre>
	{/if}
</details>

<Sheet bind:open={parentOpen} title={t('settings.parent_add')}>
	<form onsubmit={addParent}>
		<label>{t('login.name')}<input bind:value={newParent.name} required autocapitalize="none" autocomplete="off" /></label>
		<label>
			{t('login.password')}
			<input type="password" bind:value={newParent.password} minlength="8" required autocomplete="new-password" />
			<span class="hint">{t('setup.password_hint')}</span>
		</label>
		<button>{t('common.add')}</button>
	</form>
</Sheet>

<Sheet bind:open={ruleOpen} title={t('settings.rule_add')}>
	<form onsubmit={addRule}>
		<label>{t('settings.rule_name')}<input bind:value={newRule.name} required /></label>
		<label>{t('settings.rule_key')}<input bind:value={newRule.key} required pattern="[a-z0-9._-]+" autocapitalize="none" /></label>
		<label>
			{t('settings.rule_regex')}
			<input bind:value={newRule.cmdline_regex} required autocapitalize="none" spellcheck="false" />
			<span class="hint">{t('settings.rule_regex_hint')}</span>
		</label>
		<label>{t('settings.rule_scope')}<input bind:value={newRule.scope_prefix} autocapitalize="none" /></label>
		<button>{t('common.add')}</button>
	</form>
</Sheet>

<style>
	pre,
	code {
		font-size: 0.78rem;
		word-break: break-all;
		white-space: pre-wrap;
	}
	details.card summary {
		cursor: pointer;
		min-height: 2rem;
	}
</style>
