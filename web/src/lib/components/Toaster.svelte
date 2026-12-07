<script lang="ts">
	import { closeToast, pauseToast, resumeToast, toasts } from '../toast.svelte.ts';
	import { t } from '../i18n.svelte.ts';
</script>

<div class="toaster" aria-live="polite" role="status">
	{#if toasts.current}
		{@const c = toasts.current}
		<div
			class="toast {c.kind}"
			onmouseenter={pauseToast}
			onmouseleave={resumeToast}
			onfocusin={pauseToast}
			onfocusout={resumeToast}
			role="group"
		>
			<span>{c.text}</span>
			{#if c.action}
				<button
					class="link"
					onclick={async () => {
						const run = c.action!.run;
						closeToast();
						await run();
					}}>{c.action.label}</button
				>
			{/if}
			<button class="ghost icon-only" onclick={closeToast} aria-label={t('common.close')}>✕</button>
		</div>
	{/if}
</div>

<style>
	.toaster {
		position: fixed;
		left: 0;
		right: 0;
		bottom: calc(4.5rem + env(safe-area-inset-bottom));
		display: flex;
		justify-content: center;
		pointer-events: none;
		z-index: 20;
		padding: 0 0.75rem;
	}
	@media (min-width: 52rem) {
		.toaster {
			bottom: 1.5rem;
		}
	}
	.toast {
		pointer-events: auto;
		display: flex;
		align-items: center;
		gap: 0.75rem;
		max-width: 32rem;
		padding: 0.6rem 0.6rem 0.6rem 1rem;
		border-radius: 12px;
		background: var(--fg);
		color: var(--bg);
		box-shadow: 0 6px 24px rgb(0 0 0 / 0.25);
	}
	.toast.error {
		background: var(--bad);
		color: #fff;
	}
	.toast span {
		flex: 1;
	}
	.toast .link {
		color: var(--brand);
		font-weight: 600;
	}
	.toast .ghost {
		color: inherit;
	}
</style>
