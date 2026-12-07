<script lang="ts">
	// Four tabs at the bottom on phones, a side bar on wide screens.
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
	import { t } from '../i18n.svelte.ts';
	import Icon from './Icon.svelte';
	import Logo from './Logo.svelte';

	let { requests = 0 }: { requests?: number } = $props();

	const tabs = [
		{ href: resolve('/'), key: 'tab.today', icon: 'today', match: (p: string) => p === resolve('/') || p.startsWith(resolve('/') + 'persons') },
		{ href: resolve('/requests'), key: 'tab.requests', icon: 'inbox', match: (p: string) => p.startsWith(resolve('/requests')) },
		{ href: resolve('/devices'), key: 'tab.devices', icon: 'monitor', match: (p: string) => p.startsWith(resolve('/devices')) },
		{ href: resolve('/settings'), key: 'tab.settings', icon: 'settings', match: (p: string) => p.startsWith(resolve('/settings')) }
	];
</script>

<nav class="tabbar" aria-label={t('tab.label')}>
	<span class="brand"><Logo /></span>
	{#each tabs as tab}
		{@const on = tab.match(page.url.pathname)}
		<a href={tab.href} class:on aria-current={on ? 'page' : undefined}>
			<span class="ic"
				><Icon name={tab.icon} size={22} />
				{#if tab.icon === 'inbox' && requests > 0}<span class="badge" aria-label={t('tab.open_requests', requests)}
						>{requests}</span
					>{/if}</span
			>
			<span class="label">{t(tab.key)}</span>
		</a>
	{/each}
</nav>

<style>
	.tabbar {
		position: fixed;
		z-index: 10;
		left: 0;
		right: 0;
		bottom: 0;
		display: flex;
		background: var(--card);
		border-top: 1px solid var(--line);
		padding-bottom: env(safe-area-inset-bottom);
	}
	.brand {
		display: none;
	}
	a {
		flex: 1;
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 0.1rem;
		padding: 0.45rem 0 0.35rem;
		min-height: 3.5rem;
		color: var(--muted);
		text-decoration: none;
		font-size: 0.75rem;
	}
	a.on {
		color: var(--accent);
		font-weight: 600;
	}
	.ic {
		position: relative;
	}
	.badge {
		position: absolute;
		top: -0.35rem;
		right: -0.7rem;
		min-width: 1.15rem;
		height: 1.15rem;
		padding: 0 0.3rem;
		border-radius: 99px;
		background: var(--bad);
		color: #fff;
		font-size: 0.72rem;
		font-weight: 700;
		line-height: 1.15rem;
		text-align: center;
	}
	@media (min-width: 52rem) {
		.tabbar {
			top: 0;
			right: auto;
			width: 13rem;
			flex-direction: column;
			border-top: 0;
			border-right: 1px solid var(--line);
			padding: 1rem 0.6rem;
			gap: 0.2rem;
		}
		.brand {
			display: block;
			padding: 0.2rem 0.6rem 1rem;
		}
		a {
			flex: none;
			flex-direction: row;
			gap: 0.7rem;
			padding: 0.6rem;
			min-height: 0;
			border-radius: 8px;
			font-size: 1rem;
		}
		a.on {
			background: color-mix(in srgb, var(--brand) 15%, transparent);
		}
	}
</style>
