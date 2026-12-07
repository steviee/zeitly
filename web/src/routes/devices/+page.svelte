<script lang="ts">
	import { resolve } from '$app/paths';
	import { get, type Device } from '#lib/api.ts';
	import { ago, t } from '#lib/i18n.svelte.ts';
	import { live, loaded, session } from '#lib/state.svelte.ts';
	import Icon from '#lib/components/Icon.svelte';

	let devices = $state<Device[] | null>(null);
	let error = $state('');

	$effect(() => {
		live.tick;
		get<Device[]>('/devices')
			.then((d) => {
				devices = d;
				loaded();
				error = '';
			})
			.catch((e) => {
				if (!devices) error = (e as Error).message || t('app.unreachable');
			});
	});

	function deviceState(d: Device): { text: string; tone: string; icon: string } {
		if (d.uninstall_pending) return { text: t('devices.uninstalling'), tone: 'warn', icon: 'off' };
		if (!d.online) return { text: d.last_seen ? t('devices.offline_since', ago(d.last_seen)) : t('devices.never'), tone: 'muted', icon: 'off' };
		if (d.part_state === 'error') return { text: t('devices.part_error'), tone: 'bad', icon: 'alert' };
		return { text: t('devices.online'), tone: 'ok', icon: 'check' };
	}
</script>

<svelte:head><title>{t('tab.devices')} · zeitly</title></svelte:head>

<h1>{t('tab.devices')}</h1>
{#if error}<p class="error">{error}</p>{/if}

{#if devices}
	{#if devices.length}
		<ul class="list card">
			{#each devices as d (d.id)}
				{@const s = deviceState(d)}
				<li>
					<a class="dev" href={resolve('/devices/[id]', { id: String(d.id) })}>
						<Icon name="monitor" />
						<span>
							<strong>{d.hostname || d.ssh_host}</strong><br />
							<span class="tone-{s.tone}"><Icon name={s.icon} size={14} /> {s.text}</span>
						</span>
					</a>
					<Icon name="chevron" />
				</li>
			{/each}
		</ul>
	{:else}
		<p class="muted">{t('devices.none')}</p>
	{/if}
	{#if session.me?.can_add_devices}
		<a class="button" href={resolve('/devices/new')}><Icon name="plus" /> {t('devices.add')}</a>
	{:else}
		<p class="hint">{t('devices.wizard_off')}</p>
	{/if}
{:else if !error}
	<p class="muted">{t('common.loading')}</p>
{/if}

<style>
	.dev {
		display: flex;
		gap: 0.7rem;
		align-items: center;
		color: inherit;
		text-decoration: none;
		flex: 1;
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
</style>
