<script lang="ts">
	// One kid on "Heute": one number, why the day ends, the day bar and the
	// frequent actions (review 8.3).
	import { resolve } from '$app/paths';
	import type { Person } from '../api.ts';
	import { grant, unlock } from '../actions.ts';
	import { dur, t } from '../i18n.svelte.ts';
	import { endsLine, leftNow, statusView } from '../status.ts';
	import DayBar from './DayBar.svelte';
	import Icon from './Icon.svelte';
	import LockSheet from './LockSheet.svelte';
	import MessageSheet from './MessageSheet.svelte';

	let { person, now, changed }: { person: Person; now: Date; changed: () => void } = $props();

	let st = $derived(statusView(person.today));
	let left = $derived(leftNow(person.today, now));
	let line = $derived(endsLine(person.today));
	let lockOpen = $state(false);
	let messageOpen = $state(false);
</script>

<article class="card person tone-{st.tone}">
	<a class="head" href={resolve('/persons/[id]', { id: String(person.id) })}>
		<h3>{person.name}</h3>
		<span class="status"><Icon name={st.icon} size={16} /> {st.word}</span>
		<Icon name="chevron" size={18} />
	</a>
	<div class="number">
		{#if left === null}
			<span class="big">{t('card.no_limit')}</span>
		{:else}
			<span class="big">{dur(left)}</span> <span class="muted">{t('card.left')}</span>
		{/if}
	</div>
	{#if line}<p class="line">{line}</p>{/if}
	<DayBar today={person.today} {now} />
	{#if person.today.apps?.length}
		<p class="apps muted">{person.today.apps.join(', ')}</p>
	{/if}
	<div class="actions">
		<button onclick={() => grant(person.id, person.name, 15, changed)}>+15</button>
		<button onclick={() => grant(person.id, person.name, 30, changed)}>+30</button>
		{#if person.today.locked}
			<button class="secondary" onclick={() => unlock(person.id, person.name, changed)}
				><Icon name="unlock" size={18} /> {t('card.unlock')}</button
			>
		{:else}
			<button class="secondary" onclick={() => (lockOpen = true)}><Icon name="lock" size={18} /> {t('card.lock')}</button>
		{/if}
		<button class="secondary msg" onclick={() => (messageOpen = true)} aria-label={t('message.title', person.name)} title={t('message.title', person.name)}
			><Icon name="message" size={18} /></button
		>
	</div>
</article>

<LockSheet bind:open={lockOpen} personId={person.id} name={person.name} done={changed} />
<MessageSheet bind:open={messageOpen} personId={person.id} name={person.name} done={changed} />

<style>
	.head {
		display: flex;
		align-items: center;
		gap: 0.6rem;
		color: inherit;
		text-decoration: none;
		min-height: 2.75rem;
	}
	.head h3 {
		font-size: 1.15rem;
		margin: 0;
	}
	.status {
		flex: 1;
		color: var(--muted);
		font-size: 0.92rem;
	}
	.tone-ok .status {
		color: var(--ok);
	}
	.tone-bad .status {
		color: var(--bad);
	}
	.tone-warn .status {
		color: var(--warn);
	}
	.big {
		font-size: 2rem;
		font-weight: 700;
		letter-spacing: -0.02em;
		font-variant-numeric: tabular-nums;
	}
	.line {
		margin: 0;
	}
	.apps {
		margin: 0.3rem 0 0;
		font-size: 0.9rem;
	}
	.actions {
		display: flex;
		gap: 0.5rem;
		margin-top: 0.8rem;
	}
	.actions button {
		flex: 1;
		min-height: 2.75rem;
	}
	.actions button.msg {
		flex: 0 0 2.75rem;
		padding: 0;
	}
</style>
