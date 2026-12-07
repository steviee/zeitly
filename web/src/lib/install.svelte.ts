// Offering the install (PWA spec 8.2): Chrome/Edge give us an install
// prompt, Safari on iPhone/iPad only "Share → Add to Home Screen".

interface InstallPromptEvent extends Event {
	prompt(): Promise<void>;
	userChoice: Promise<{ outcome: 'accepted' | 'dismissed' }>;
}

export const install = $state({
	standalone: false,
	canPrompt: false,
	ios: false,
	firefoxAndroid: false,
	dismissed: false
});

let deferred: InstallPromptEvent | null = null;

if (typeof window !== 'undefined') {
	const ua = navigator.userAgent;
	install.standalone =
		window.matchMedia('(display-mode: standalone)').matches ||
		(navigator as unknown as { standalone?: boolean }).standalone === true;
	install.ios = /iPhone|iPad|iPod/.test(ua) || (ua.includes('Macintosh') && navigator.maxTouchPoints > 1);
	install.firefoxAndroid = /Android/.test(ua) && /Firefox/.test(ua);
	install.dismissed = localStorage.getItem('zeitly.setup.dismissed') === '1';
	window.addEventListener('beforeinstallprompt', (e) => {
		e.preventDefault();
		deferred = e as InstallPromptEvent;
		install.canPrompt = true;
	});
	window.addEventListener('appinstalled', () => {
		install.standalone = true;
		install.canPrompt = false;
	});
}

export async function promptInstall() {
	const nav = navigator as unknown as { install?: () => Promise<unknown> };
	if (typeof nav.install === 'function') {
		try {
			await nav.install();
			return;
		} catch {
			/* fall back to the saved event */
		}
	}
	if (!deferred) return;
	await deferred.prompt();
	const choice = await deferred.userChoice;
	if (choice.outcome === 'accepted') install.canPrompt = false;
	deferred = null;
}

export function dismissSetup() {
	install.dismissed = true;
	localStorage.setItem('zeitly.setup.dismissed', '1');
}

/** Whether there is an install step to show at all on this device. */
export function installStep(): 'prompt' | 'ios' | 'firefox' | null {
	if (install.standalone) return null;
	if (install.canPrompt) return 'prompt';
	if (install.ios) return 'ios';
	if (install.firefoxAndroid) return 'firefox';
	return null;
}
