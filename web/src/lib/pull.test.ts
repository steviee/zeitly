import { afterEach, describe, expect, it } from 'vitest';
import { MAX, SLOP, THRESHOLD, canStart, direction, resist } from './pull.ts';

describe('resist', () => {
	it('moves the indicator half the finger distance up to the threshold', () => {
		expect(resist(-20)).toBe(0);
		expect(resist(0)).toBe(0);
		expect(resist(40)).toBe(20);
		expect(resist(THRESHOLD * 2)).toBe(THRESHOLD);
	});

	it('gets stiffer past the threshold and never passes MAX', () => {
		const a = resist(THRESHOLD * 2 + 40);
		const b = resist(THRESHOLD * 2 + 80);
		expect(a).toBeGreaterThan(THRESHOLD);
		expect(b - a).toBeLessThan(a - THRESHOLD);
		expect(resist(5000)).toBeLessThanOrEqual(MAX);
		expect(resist(5000)).toBeGreaterThan(MAX - 1);
	});
});

describe('direction', () => {
	it('waits until the finger moved more than the slop', () => {
		expect(direction(0, SLOP - 1)).toBe('pending');
		expect(direction(3, -3)).toBe('pending');
	});

	it('is a pull only when it goes down more than sideways', () => {
		expect(direction(2, 20)).toBe('pull');
		expect(direction(-15, 20)).toBe('pull');
		expect(direction(30, 20)).toBe('none');
		expect(direction(0, -20)).toBe('none');
	});
});

describe('canStart', () => {
	afterEach(() => (document.body.innerHTML = ''));

	it('starts only at the very top of the page', () => {
		document.body.innerHTML = '<main><p id="p">Hi</p></main>';
		const p = document.getElementById('p');
		expect(canStart(p, 0)).toBe(true);
		expect(canStart(p, 1)).toBe(false);
	});

	it('does not start in form fields, dialogs or marked areas', () => {
		document.body.innerHTML = `
			<input id="i"><textarea id="t"></textarea>
			<div data-no-pull><span id="n">x</span></div>
			<dialog><p id="d">x</p></dialog>`;
		for (const id of ['i', 't', 'n', 'd']) expect(canStart(document.getElementById(id), 0), id).toBe(false);
	});

	it('does not start while a sheet is open', () => {
		document.body.innerHTML = '<p id="p">x</p><dialog open><p>sheet</p></dialog>';
		expect(canStart(document.getElementById('p'), 0)).toBe(false);
	});

	it('does not start in an area that scrolls sideways', () => {
		document.body.innerHTML = '<div id="row" style="overflow-x: auto"><span id="chip">Mo</span></div>';
		const row = document.getElementById('row')!;
		Object.defineProperty(row, 'scrollWidth', { value: 600, configurable: true });
		Object.defineProperty(row, 'clientWidth', { value: 300 });
		expect(canStart(document.getElementById('chip'), 0)).toBe(false);
		// The same box without overflow is fine.
		Object.defineProperty(row, 'scrollWidth', { value: 300 });
		expect(canStart(document.getElementById('chip'), 0)).toBe(true);
	});

	it('does not start in an inner list that is scrolled down', () => {
		document.body.innerHTML = '<div id="box" style="overflow-y: auto"><span id="x">x</span></div>';
		const box = document.getElementById('box')!;
		box.scrollTop = 0;
		expect(canStart(document.getElementById('x'), 0)).toBe(true);
		Object.defineProperty(box, 'scrollTop', { value: 50 });
		expect(canStart(document.getElementById('x'), 0)).toBe(false);
	});
});
