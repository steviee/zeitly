<script lang="ts">
	// "Sperren" never fires on one tap (review): this sheet's big first
	// button locks now; below, 30 minutes or until a time.
	import Sheet from './Sheet.svelte';
	import { lock } from '../actions.ts';
	import { t } from '../i18n.svelte.ts';

	let {
		open = $bindable(false),
		personId,
		name,
		done
	}: { open: boolean; personId: number; name: string; done?: () => void } = $props();

	// Prefilled with the next full hour, so one tap is enough.
	const nextHour = () => `${String((new Date().getHours() + 1) % 24).padStart(2, '0')}:00`;
	let until = $state(nextHour());
	$effect(() => {
		if (open) until = nextHour();
	});

	async function go(u: Date | null) {
		open = false;
		await lock(personId, name, u, done);
	}

	function untilDate(v: string): Date | null {
		const [h, m] = v.split(':').map(Number);
		if (Number.isNaN(h)) return null;
		const d = new Date();
		d.setHours(h, m, 0, 0);
		if (d <= new Date()) d.setDate(d.getDate() + 1);
		return d;
	}
</script>

<Sheet bind:open title={t('lock.title', name)}>
	<p class="muted">{t('lock.hint')}</p>
	<button class="big danger" onclick={() => go(null)}>{t('lock.now')}</button>
	<div class="row">
		<button class="secondary" onclick={() => go(new Date(Date.now() + 30 * 60000))}>{t('lock.30')}</button>
		<form
			class="until"
			onsubmit={(e) => {
				e.preventDefault();
				const d = untilDate(until);
				if (d) go(d);
			}}
		>
			<label>
				<span class="sr-only">{t('lock.until_label')}</span>
				<input type="time" bind:value={until} required />
			</label>
			<button class="secondary" type="submit">{t('lock.until')}</button>
		</form>
	</div>
</Sheet>

<style>
	.big {
		width: 100%;
		min-height: 3.2rem;
		font-size: 1.1rem;
		margin: 0.5rem 0 0.8rem;
	}
	.row {
		display: grid;
		gap: 0.5rem;
	}
	.until {
		display: flex;
		gap: 0.5rem;
	}
	.until label {
		margin: 0;
		flex: 1;
	}
	.until input {
		width: 100%;
	}
</style>
