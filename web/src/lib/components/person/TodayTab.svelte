<script lang="ts">
	import { onMount } from 'svelte';
	import { get, post, type Message, type PersonDetail, type Request, type TimelineEntry } from '../../api.ts';
	import { grant, unlock, withdrawMessage } from '../../actions.ts';
	import { dur, hm, locale, t } from '../../i18n.svelte.ts';
	import { live } from '../../state.svelte.ts';
	import { endsLine, leftNow, statusView } from '../../status.ts';
	import { toastError } from '../../toast.svelte.ts';
	import DayBar from '../DayBar.svelte';
	import Icon from '../Icon.svelte';
	import LockSheet from '../LockSheet.svelte';
	import MessageSheet from '../MessageSheet.svelte';
	import RequestCard from '../RequestCard.svelte';

	let { person, changed }: { person: PersonDetail; changed: () => void } = $props();

	let now = $state(new Date());
	let lockOpen = $state(false);
	let dayOffset = $state(0); // 0 today, 1 yesterday, …
	let entries = $state<TimelineEntry[] | null>(null);
	let requests = $state<Request[]>([]);
	let messageOpen = $state(false);
	let messages = $state<Message[]>([]);

	$effect(() => {
		live.tick;
		get<Message[]>(`/persons/${person.id}/messages`)
			.then((m) => (messages = m))
			.catch(() => {});
	});

	function messageState(m: Message): string {
		switch (m.state) {
			case 'read':
				return t('messages.state.read', hm(m.read_at!), m.read_on ?? '');
			case 'shown':
				return t(m.ack_required ? 'messages.state.unread' : 'messages.state.shown', hm(m.shown_at!), m.shown_on ?? '');
			default:
				return t('messages.state.' + m.state);
		}
	}

	// The kid's open requests, answerable right here too.
	$effect(() => {
		live.tick;
		get<Request[]>('/requests')
			.then((r) => (requests = r.filter((q) => q.person_id === person.id)))
			.catch(() => {});
	});

	let d = $derived(person.today);
	let st = $derived(statusView(d));
	let left = $derived(leftNow(d, now));

	onMount(() => {
		const id = setInterval(() => (now = new Date()), 30000);
		return () => clearInterval(id);
	});

	function isoDay(offset: number): string {
		const x = new Date();
		x.setDate(x.getDate() - offset);
		return `${x.getFullYear()}-${String(x.getMonth() + 1).padStart(2, '0')}-${String(x.getDate()).padStart(2, '0')}`;
	}

	$effect(() => {
		live.tick;
		const q = dayOffset === 0 ? '' : '?day=' + isoDay(dayOffset);
		get<{ entries: TimelineEntry[] }>(`/persons/${person.id}/timeline${q}`)
			.then((r) => (entries = r.entries))
			.catch(() => (entries = []));
	});

	async function setRequestsOff(off: boolean) {
		try {
			await post(`/persons/${person.id}/requests-off`, { off });
			changed();
		} catch (e) {
			toastError(e);
		}
	}

	const icons: Record<string, string> = {
		used: 'play',
		grant: 'plus',
		lock: 'lock',
		unlock: 'unlock',
		request: 'inbox',
		approved: 'check',
		denied: 'x',
		locked: 'lock',
		ended: 'off',
		message: 'message',
		message_read: 'read'
	};
</script>

{#each requests as req (req.id)}
	<RequestCard {req} done={changed} />
{/each}

<section class="card">
	<p class="status tone-{st.tone}"><Icon name={st.icon} /> {st.word}</p>
	{#if left !== null}
		<p class="big">{dur(left)} <span class="muted">{t('card.left')}</span></p>
	{:else}
		<p class="big">{t('card.no_limit')}</p>
	{/if}
	{#if endsLine(d)}<p class="muted">{endsLine(d)}</p>{/if}
	<DayBar today={d} {now} />
	<p class="hint">
		{t('person.used_today', dur(d.used_min))}{#if d.granted_min}, {t('person.granted_today', dur(d.granted_min))}{/if}
		{#if d.apps?.length}<br />{t('person.apps_now', d.apps.join(', '))}{/if}
	</p>

	<div class="grid">
		{#each [15, 30, 60] as m (m)}
			<button onclick={() => grant(person.id, person.name, m, changed)}>+{m}</button>
		{/each}
		{#if d.locked}
			<button class="secondary" onclick={() => unlock(person.id, person.name, changed)}><Icon name="unlock" /> {t('card.unlock')}</button>
		{:else}
			<button class="secondary" onclick={() => (lockOpen = true)}><Icon name="lock" /> {t('card.lock')}</button>
		{/if}
		<button class="secondary" onclick={() => (messageOpen = true)}><Icon name="message" /> {t('message.button')}</button>
	</div>

	<label class="check">
		<input type="checkbox" checked={d.requests_off} onchange={(e) => setRequestsOff(e.currentTarget.checked)} />
		<span>{t('person.requests_off')}<br /><span class="hint">{t('person.requests_off_hint')}</span></span>
	</label>
</section>

{#if messages.length}
	<section class="card">
		<h2>{t('messages.title')}</h2>
		<ul class="msgs">
			{#each messages as m (m.id)}
				<li class="state-{m.state}">
					<Icon name={m.state === 'read' ? 'read' : 'message'} size={18} />
					<div>
						<p class="text">{m.text}</p>
						<p class="hint">{t('messages.by', hm(m.sent_at), m.sent_by)} · {messageState(m)}</p>
					</div>
					{#if m.state === 'sent' || (m.state === 'shown' && m.ack_required)}
						<button class="ghost" onclick={() => withdrawMessage(person.id, m.id, changed)}>{t('messages.withdraw')}</button>
					{/if}
				</li>
			{/each}
		</ul>
	</section>
{/if}

{#if person.admin_warning}
	<p class="warning">{t('person.admin_warning')}</p>
{/if}

<section class="card">
	<div class="head">
		<h2>{t('timeline.title')}</h2>
		<select bind:value={dayOffset} aria-label={t('timeline.day')}>
			<option value={0}>{t('timeline.today')}</option>
			<option value={1}>{t('timeline.yesterday')}</option>
			{#each [2, 3, 4, 5, 6] as o (o)}
				<option value={o}>{new Date(Date.now() - o * 86400000).toLocaleDateString(locale(), { weekday: 'long', day: 'numeric', month: 'numeric' })}</option>
			{/each}
		</select>
	</div>
	{#if entries === null}
		<p class="muted">{t('common.loading')}</p>
	{:else if entries.length === 0}
		<p class="muted">{t('timeline.empty')}</p>
	{:else}
		<ol class="tl">
			{#each entries as e, i (i)}
				<li>
					<time datetime={e.at}>{hm(e.at)}</time>
					<Icon name={icons[e.kind] ?? 'chevron'} size={16} />
					<span>{e.text}</span>
				</li>
			{/each}
		</ol>
	{/if}
</section>

<LockSheet bind:open={lockOpen} personId={person.id} name={person.name} done={changed} />
<MessageSheet bind:open={messageOpen} personId={person.id} name={person.name} done={changed} />

<style>
	.status {
		display: flex;
		gap: 0.4rem;
		align-items: center;
		font-weight: 600;
		margin: 0;
	}
	.tone-ok {
		color: var(--ok);
	}
	.tone-bad {
		color: var(--bad);
	}
	.tone-warn {
		color: var(--warn);
	}
	.tone-muted {
		color: var(--muted);
	}
	.big {
		font-size: 2rem;
		font-weight: 700;
		margin: 0.3rem 0 0;
	}
	.big .muted {
		font-size: 1rem;
		font-weight: 400;
	}
	.grid {
		display: grid;
		grid-template-columns: repeat(3, 1fr);
		gap: 0.5rem;
		margin: 0.9rem 0;
	}
	.grid > .secondary {
		grid-column: 1 / -1;
	}
	@media (min-width: 34rem) {
		.grid {
			grid-template-columns: repeat(3, 1fr) auto auto;
		}
		.grid > .secondary {
			grid-column: auto;
		}
	}
	.head {
		display: flex;
		flex-wrap: wrap;
		justify-content: space-between;
		align-items: center;
		gap: 0.5rem;
	}
	.head select {
		flex: 1 1 9rem;
		max-width: 16rem;
	}
	.head h2 {
		margin: 0;
	}
	.tl {
		list-style: none;
		padding: 0;
		margin: 0.6rem 0 0;
	}
	.tl li {
		display: grid;
		grid-template-columns: 3.2rem 1.2rem 1fr;
		gap: 0.4rem;
		align-items: start;
		padding: 0.35rem 0;
		border-bottom: 1px solid var(--line);
	}
	.tl li:last-child {
		border-bottom: 0;
	}
	.msgs {
		list-style: none;
		padding: 0;
		margin: 0.4rem 0 0;
	}
	.msgs li {
		display: grid;
		grid-template-columns: 1.4rem 1fr auto;
		gap: 0.5rem;
		align-items: start;
		padding: 0.5rem 0;
		border-bottom: 1px solid var(--line);
	}
	.msgs li:last-child {
		border-bottom: 0;
	}
	.msgs p {
		margin: 0;
	}
	.msgs .text {
		overflow-wrap: anywhere;
	}
	.msgs .state-read :global(.icon) {
		color: var(--ok);
	}
	.msgs .state-expired .hint {
		color: var(--warn);
	}
	.msgs .state-withdrawn .text {
		text-decoration: line-through;
		color: var(--muted);
	}
	.tl time {
		color: var(--muted);
		font-variant-numeric: tabular-nums;
	}
</style>
