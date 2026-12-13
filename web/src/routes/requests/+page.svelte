<script lang="ts">
	import { get, type Request } from '#lib/api.ts';
	import { dur, t, when } from '#lib/i18n.svelte.ts';
	import { live, loaded } from '#lib/state.svelte.ts';
	import RequestCard from '#lib/components/RequestCard.svelte';

	let open = $state<Request[] | null>(null);
	let done = $state<Request[]>([]);
	let error = $state('');

	async function load() {
		try {
			[open, done] = await Promise.all([get<Request[]>('/requests'), get<Request[]>('/requests?state=done')]);
			loaded();
			error = '';
		} catch (e) {
			if (!open) error = (e as Error).message || t('app.unreachable');
		}
	}

	$effect(() => {
		live.tick;
		load();
	});

	function outcome(r: Request): string {
		const by = r.decided_by === 'push' ? t('requests.by_push') : (r.decided_by ?? '');
		switch (r.status) {
			case 'approved':
				return by ? t('requests.approved_by', dur(r.granted_min), by) : t('requests.approved', dur(r.granted_min));
			case 'denied':
				return by ? t('requests.denied_by', by) : t('requests.denied');
			default:
				return t('requests.expired');
		}
	}
</script>

<svelte:head><title>{t('tab.requests')} · zeitly</title></svelte:head>

<h1>{t('tab.requests')}</h1>
{#if error}<p class="error">{error}</p>{/if}

{#if open}
	{#each open as req (req.id)}
		<RequestCard {req} done={load} />
	{:else}
		<p class="muted">{t('requests.none')}</p>
	{/each}

	{#if done.length}
		<h2>{t('requests.done')}</h2>
		<ul class="list card">
			{#each done as r (r.id)}
				<li>
					<span>
						<strong>{t('request.asks', r.person, dur(r.minutes))}</strong>
						{#if r.reason}<span class="muted">{t('common.quote', r.reason)}</span>{/if}
						<br /><span class="hint">{outcome(r)}</span>
					</span>
					<span class="hint">{when(r.created_at)}</span>
				</li>
			{/each}
		</ul>
	{/if}
{:else if !error}
	<p class="muted">{t('common.loading')}</p>
{/if}
