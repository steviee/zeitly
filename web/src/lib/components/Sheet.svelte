<script lang="ts">
	// A bottom sheet on phones, a centred dialog on wide screens (<dialog>,
	// so focus, Escape and the backdrop come from the browser).
	import type { Snippet } from 'svelte';
	import { t } from '../i18n.svelte.ts';

	let {
		open = $bindable(false),
		title,
		children
	}: { open: boolean; title: string; children: Snippet } = $props();

	let dialog: HTMLDialogElement;
	// Several sheets live on one page: each needs its own title id.
	const uid = $props.id();
	const titleId = `${uid}-title`;

	$effect(() => {
		if (open && !dialog.open) {
			dialog.showModal();
			// Start in the first field, not on the close button.
			queueMicrotask(() => dialog.querySelector<HTMLElement>('.body input:is([type=text], [type=password], :not([type])), .body textarea')?.focus());
		}
		if (!open && dialog.open) dialog.close();
	});
</script>

<dialog
	bind:this={dialog}
	onclose={() => (open = false)}
	onclick={(e) => {
		if (e.target === dialog) open = false;
	}}
	aria-labelledby={titleId}
>
	<div class="sheet">
		<header>
			<h2 id={titleId}>{title}</h2>
			<button class="ghost icon-only" onclick={() => (open = false)} aria-label={t('common.close')}>✕</button>
		</header>
		<div class="body">{#if open}{@render children()}{/if}</div>
	</div>
</dialog>

<style>
	dialog {
		border: 0;
		padding: 0;
		background: var(--card);
		color: var(--fg);
		width: min(32rem, 100vw);
		max-height: 90dvh;
		border-radius: 16px;
		box-shadow: 0 10px 40px rgb(0 0 0 / 0.25);
	}
	dialog::backdrop {
		background: rgb(0 0 0 / 0.4);
	}
	@media (max-width: 40rem) {
		dialog {
			margin: auto 0 0;
			width: 100vw;
			max-width: 100vw;
			border-radius: 16px 16px 0 0;
		}
	}
	.sheet {
		padding: 1rem 1rem calc(1rem + env(safe-area-inset-bottom));
	}
	header {
		display: flex;
		justify-content: space-between;
		align-items: center;
		margin-bottom: 0.75rem;
	}
	h2 {
		margin: 0;
		font-size: 1.15rem;
	}
</style>
