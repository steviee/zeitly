<script lang="ts">
	// Answering from a notification: the token stands in for the session
	// (iPhone web app notifications have no buttons, PWA spec 8.3).
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
	import { ApiError, get, post, type Request } from '#lib/api.ts';
	import { dur, t, ago } from '#lib/i18n.svelte.ts';
	import { session } from '#lib/state.svelte.ts';
	import Logo from '#lib/components/Logo.svelte';

	let req = $state<Request | null>(null);
	let message = $state('');
	let gone = $state(false);
	let busy = $state(false);

	const path = $derived('/action/' + encodeURIComponent(page.params.token ?? ''));

	$effect(() => {
		get<Request>(path)
			.then((r) => (req = r))
			.catch((e) => fail(e));
	});

	function fail(e: unknown) {
		gone = true;
		message = e instanceof ApiError && e.message ? e.message : t('app.unreachable');
		if (e instanceof ApiError && e.status === 409) req = null;
	}

	let choices = $derived(
		req ? [...new Set([req.minutes, 15, 30, 60])].filter((m) => m > 0 && m <= 600).sort((a, b) => a - b) : []
	);

	async function answer(approve: boolean, minutes = 0) {
		if (!req) return;
		busy = true;
		try {
			await post(path, approve ? { approve, minutes } : { approve });
			message = approve ? t('toast.approved', dur(minutes), req.person) : t('toast.denied', req.person);
			req = null;
			gone = true;
		} catch (e) {
			fail(e);
		} finally {
			busy = false;
		}
	}
</script>

<svelte:head><title>{t('tab.requests')} · zeitly</title></svelte:head>

<div class="wrap">
	<Logo size="1.8rem" />
	{#if req}
		<div class="card">
			<h1>{t('request.asks_full', req.person, dur(req.minutes))}</h1>
			<p class="muted">
				{req.device} · {ago(req.created_at)}
				{#if req.reason}<br />{t('common.quote', req.reason)}{/if}
			</p>
			<div class="answers">
				{#each choices as m (m)}
					<button disabled={busy} onclick={() => answer(true, m)}>+{dur(m)}</button>
				{/each}
				<button class="secondary" disabled={busy} onclick={() => answer(false)}>{t('request.no')}</button>
			</div>
		</div>
	{:else if gone}
		<p class="card" role="status">{message}</p>
	{:else}
		<p class="muted">{t('common.loading')}</p>
	{/if}
	<a href={resolve(session.signedIn ? '/' : '/login')}>{t('action.open_app')}</a>
</div>

<style>
	.wrap {
		max-width: 26rem;
		margin: 6vh auto 0;
		display: flex;
		flex-direction: column;
		gap: 1.2rem;
		align-items: center;
		text-align: center;
	}
	.wrap > .card {
		width: 100%;
	}
	.answers {
		display: grid;
		grid-template-columns: 1fr 1fr;
		gap: 0.6rem;
	}
</style>
