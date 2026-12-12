<script lang="ts">
	// "Nachricht": a short text for the kid's PC, with quick picks, an
	// optional read receipt and sound (messages spec).
	import Sheet from './Sheet.svelte';
	import { sendMessage } from '../actions.ts';
	import { t } from '../i18n.svelte.ts';

	let {
		open = $bindable(false),
		personId,
		name,
		done
	}: { open: boolean; personId: number; name: string; done?: () => void } = $props();

	const MAX = 500;
	const picks = ['message.pick.dinner', 'message.pick.stop', 'message.pick.come'];

	let text = $state('');
	let ack = $state(false);
	let sound = $state(false);
	let sending = $state(false);

	$effect(() => {
		if (open) {
			text = '';
			ack = false;
			sound = false;
		}
	});

	// Sound follows the read receipt until set on its own.
	function setAck(v: boolean) {
		ack = v;
		sound = v;
	}

	async function send(e: SubmitEvent) {
		e.preventDefault();
		const body = text.trim();
		if (!body || sending) return;
		sending = true;
		if (await sendMessage(personId, name, body, ack, sound, done)) open = false;
		sending = false;
	}
</script>

<Sheet bind:open title={t('message.title', name)}>
	<form onsubmit={send}>
		<div class="picks">
			{#each picks as p (p)}
				<button type="button" class="secondary" onclick={() => {
					text = t(p);
					if (p === 'message.pick.stop') setAck(true);
				}}>{t(p)}</button>
			{/each}
		</div>
		<label>
			<span class="sr-only">{t('message.text')}</span>
			<textarea bind:value={text} maxlength={MAX} rows="3" placeholder={t('message.placeholder')} required></textarea>
		</label>
		<label class="check">
			<input type="checkbox" checked={ack} onchange={(e) => setAck(e.currentTarget.checked)} />
			<span>{t('message.ack')}<br /><span class="hint">{t('message.ack_hint')}</span></span>
		</label>
		<label class="check">
			<input type="checkbox" bind:checked={sound} />
			<span>{t('message.sound')}</span>
		</label>
		<button class="big" type="submit" disabled={sending || !text.trim()}>{t('message.send')}</button>
	</form>
</Sheet>

<style>
	.picks {
		display: flex;
		flex-wrap: wrap;
		gap: 0.4rem;
		margin-bottom: 0.6rem;
	}
	.picks button {
		min-height: 2.5rem;
		font-size: 0.92rem;
	}
	textarea {
		width: 100%;
		box-sizing: border-box;
	}
	.big {
		width: 100%;
		min-height: 3rem;
		margin-top: 0.6rem;
	}
</style>
