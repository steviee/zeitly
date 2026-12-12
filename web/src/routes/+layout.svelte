<script lang="ts">
	import '../app.css';
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
	import { get, onUnauthorized, type Request } from '#lib/api.ts';
	import { i18n, setLang, t, hm } from '#lib/i18n.svelte.ts';
	import { checkAuth, connectLive, disconnectLive, live, refresh, session } from '#lib/state.svelte.ts';
	import { toast } from '#lib/toast.svelte.ts';
	import { checkForUpdate } from '#lib/update.ts';
	import TabBar from '#lib/components/TabBar.svelte';
	import Toaster from '#lib/components/Toaster.svelte';
	import Logo from '#lib/components/Logo.svelte';
	import PullToRefresh from '#lib/components/PullToRefresh.svelte';
	import type { LayoutProps } from './$types';

	let { children }: LayoutProps = $props();

	// Pages that work without a session.
	const open = (p: string) =>
		p.startsWith(resolve('/login')) || p.startsWith(resolve('/setup')) || p.startsWith(resolve('/') + 'r/');

	let failed = $state(false);
	let openRequests = $state(0);

	onMount(() => {
		document.documentElement.lang = i18n.lang;
		const off = onUnauthorized(() => {
			session.signedIn = false;
		});
		checkAuth().catch(() => (failed = true));
		return off;
	});

	// Route guard and live stream follow the sign-in state.
	$effect(() => {
		if (!session.checked) return;
		const path = page.url.pathname;
		if (session.signedIn) {
			connectLive();
			if (session.me && session.me.language !== i18n.lang && (session.me.language === 'de' || session.me.language === 'en')) {
				setLang(session.me.language);
			}
			if (path.startsWith(resolve('/login')) || path.startsWith(resolve('/setup'))) goto(resolve('/'));
		} else {
			disconnectLive();
			if (!open(path)) {
				goto(session.setupNeeded ? resolve('/setup') : resolve('/login') + '?next=' + encodeURIComponent(path));
			}
		}
	});

	// The badge on the requests tab.
	$effect(() => {
		live.tick;
		if (!session.signedIn) return;
		get<Request[]>('/requests')
			.then((r) => (openRequests = r.length))
			.catch(() => {});
	});

	let showChrome = $derived(session.signedIn && !open(page.url.pathname));

	// Pull to refresh, the side bar button and F5: reload the data only,
	// not the page (sign-in, scroll position and open tabs stay).
	let refreshing = $state(false);
	async function reload() {
		if (refreshing) return;
		refreshing = true;
		try {
			if (!(await refresh())) {
				toast(t('app.refresh_failed'), undefined, 'error');
				return;
			}
		} finally {
			refreshing = false;
		}
		checkForUpdate().catch(() => {});
	}

	function onkeydown(e: KeyboardEvent) {
		if (!showChrome || e.shiftKey || e.altKey) return;
		if (e.key === 'F5' || ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'r')) {
			e.preventDefault();
			reload();
		}
	}
</script>

<svelte:window {onkeydown} />

{#if failed}
	<main class="center">
		<Logo size="2.4rem" />
		<p class="error">{t('app.unreachable')}</p>
		<button onclick={() => location.reload()}>{t('common.retry')}</button>
	</main>
{:else if !session.checked}
	<main class="center" aria-busy="true"><Logo size="2.4rem" /></main>
{:else}
	{#if showChrome}
		<TabBar requests={openRequests} onrefresh={reload} {refreshing} />
		<PullToRefresh onrefresh={reload} {refreshing} />
	{/if}
	<div class:with-chrome={showChrome}>
		{#if showChrome && !live.online}
			<p class="offline" role="status">
				{live.since ? t('app.offline_since', hm(live.since)) : t('app.offline')}
			</p>
		{/if}
		<main>{@render children()}</main>
	</div>
	<Toaster />
{/if}

<style>
	main {
		max-width: 46rem;
		margin: 0 auto;
		padding: calc(1rem + env(safe-area-inset-top)) 1rem 1.5rem;
	}
	.with-chrome {
		padding-bottom: calc(4.5rem + env(safe-area-inset-bottom));
	}
	@media (min-width: 52rem) {
		.with-chrome {
			padding-left: 13rem;
			padding-bottom: 0;
		}
	}
	.center {
		min-height: 80dvh;
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		gap: 1rem;
		text-align: center;
	}
	.offline {
		margin: 0;
		padding: calc(0.5rem + env(safe-area-inset-top)) 1rem 0.5rem;
		background: var(--warn);
		color: #fff;
		text-align: center;
		font-weight: 500;
	}
</style>
