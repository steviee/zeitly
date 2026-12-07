<script lang="ts">
	// One setup card instead of several asks (review 8.1). Today it has the
	// install step; notifications and passkeys join when they are built.
	import { dismissSetup, install, installStep, promptInstall } from '../install.svelte.ts';
	import { t } from '../i18n.svelte.ts';
	import Icon from './Icon.svelte';

	let { inSettings = false }: { inSettings?: boolean } = $props();
	let step = $derived(installStep());
</script>

{#if step && (inSettings || !install.dismissed)}
	<section class="card setup" aria-labelledby="setup-title">
		<div class="title">
			<Icon name="download" />
			<h2 id="setup-title">{t('setupcard.title')}</h2>
			{#if !inSettings}
				<button class="ghost icon-only" onclick={dismissSetup} aria-label={t('setupcard.dismiss')}>✕</button>
			{/if}
		</div>
		<p>{t('setupcard.why')}</p>
		{#if step === 'prompt'}
			<button onclick={promptInstall}>{t('setupcard.install')}</button>
		{:else if step === 'ios'}
			<ol>
				<li>{t('setupcard.ios.1')} <Icon name="share" size={18} label={t('setupcard.ios.share')} /></li>
				<li>{t('setupcard.ios.2')}</li>
				<li>{t('setupcard.ios.3')}</li>
			</ol>
		{:else if step === 'firefox'}
			<p>{t('setupcard.firefox')}</p>
		{/if}
	</section>
{/if}

<style>
	.setup {
		border: 1px dashed var(--brand);
	}
	.title {
		display: flex;
		align-items: center;
		gap: 0.5rem;
	}
	.title h2 {
		flex: 1;
		margin: 0;
		font-size: 1.05rem;
	}
	ol {
		margin: 0.4rem 0 0;
		padding-left: 1.3rem;
	}
	li {
		margin: 0.25rem 0;
	}
</style>
