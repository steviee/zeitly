<script lang="ts">
	// The first parent login (only while none exists).
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { ApiError, post } from '#lib/api.ts';
	import { t } from '#lib/i18n.svelte.ts';
	import { checkAuth, session } from '#lib/state.svelte.ts';
	import Logo from '#lib/components/Logo.svelte';

	let name = $state('');
	let password = $state('');
	// The server log links /setup?code=… for a setup from outside.
	let code = $state(page.url.searchParams.get('code') ?? '');
	let error = $state('');
	let busy = $state(false);

	$effect(() => {
		if (session.checked && !session.setupNeeded && !session.signedIn) goto(resolve('/login'));
	});

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		error = '';
		try {
			await post('/auth/setup', session.setupHere ? { name, password } : { name, password, code: code.trim() });
			await checkAuth();
			goto(resolve('/'));
		} catch (err) {
			error = err instanceof ApiError && err.message ? err.message : t('app.unreachable');
		} finally {
			busy = false;
		}
	}
</script>

<svelte:head><title>{t('setup.title')} · zeitly</title></svelte:head>

<div class="auth">
	<Logo size="2.2rem" />
	<form class="card" onsubmit={submit}>
		<h1>{t('setup.title')}</h1>
		<p class="hint">{t('setup.intro')}</p>
		{#if error}<p class="error" role="alert">{error}</p>{/if}
		<label>{t('login.name')}<input bind:value={name} autocomplete="username" required autocapitalize="none" /></label>
		<label>
			{t('login.password')}
			<input type="password" bind:value={password} autocomplete="new-password" minlength="8" required />
			<span class="hint">{t('setup.password_hint')}</span>
		</label>
		{#if !session.setupHere}
			<label>
				{t('setup.code')}
				<input bind:value={code} required autocomplete="one-time-code" autocapitalize="none" />
				<span class="hint">{t('setup.code_hint')}</span>
			</label>
		{/if}
		<button disabled={busy}>{t('setup.submit')}</button>
	</form>
</div>

<style>
	.auth {
		max-width: 24rem;
		margin: 8vh auto 0;
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 1.5rem;
	}
	form {
		width: 100%;
	}
	button {
		width: 100%;
	}
</style>
