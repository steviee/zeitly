<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
	import { ApiError, post } from '#lib/api.ts';
	import { t } from '#lib/i18n.svelte.ts';
	import { checkAuth } from '#lib/state.svelte.ts';
	import Logo from '#lib/components/Logo.svelte';

	let name = $state('');
	let password = $state('');
	let error = $state('');
	let busy = $state(false);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		error = '';
		try {
			await post('/auth/login', { name, password });
			await checkAuth();
			const next = page.url.searchParams.get('next');
			// Only paths inside the app; never an absolute URL.
			goto(next && next.startsWith(resolve('/')) && !next.startsWith('//') ? next : resolve('/'));
		} catch (err) {
			error = err instanceof ApiError && err.message ? err.message : t('app.unreachable');
		} finally {
			busy = false;
		}
	}
</script>

<svelte:head><title>{t('login.title')} · zeitly</title></svelte:head>

<div class="auth">
	<Logo size="2.2rem" />
	<form class="card" onsubmit={submit}>
		<h1>{t('login.title')}</h1>
		{#if error}<p class="error" role="alert">{error}</p>{/if}
		<label>{t('login.name')}<input bind:value={name} autocomplete="username" required autocapitalize="none" /></label>
		<label>{t('login.password')}<input type="password" bind:value={password} autocomplete="current-password" required /></label>
		<button disabled={busy}>{t('login.submit')}</button>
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
