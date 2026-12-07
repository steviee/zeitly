<script lang="ts">
	// The wordmark is always the whole "zeitly_", never a lone letter.
	let { size = '1.25rem' }: { size?: string } = $props();
</script>

<span class="logo" style:font-size={size} aria-label="zeitly"
	><span class="mark">z</span>eitly<span class="mark">_</span></span
>

<style>
	.logo {
		font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, 'DejaVu Sans Mono', monospace;
		font-weight: 700;
		letter-spacing: -0.02em;
		white-space: nowrap;
	}
	.mark {
		color: var(--brand);
	}
</style>
