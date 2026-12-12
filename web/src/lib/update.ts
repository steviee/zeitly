// After a deployment the installed app keeps running the old version until
// it is restarted. A manual refresh asks the service worker for a new one;
// if there is one, it takes over (skipWaiting + clients.claim) and the page
// restarts on the new version.

export async function checkForUpdate(timeoutMs = 5000): Promise<boolean> {
	if (!('serviceWorker' in navigator)) return false;
	const before = navigator.serviceWorker.controller;
	if (!before) return false; // first install, nothing old to replace
	const reg = await navigator.serviceWorker.getRegistration();
	if (!reg) return false;
	try {
		await reg.update();
	} catch {
		return false; // offline: keep the running version
	}
	if (!reg.installing && !reg.waiting) return false;
	await new Promise<void>((r) => {
		navigator.serviceWorker.addEventListener('controllerchange', () => r(), { once: true });
		setTimeout(r, timeoutMs);
	});
	if (navigator.serviceWorker.controller === before) return false;
	location.reload();
	return true;
}
