// The checklist is kept in localStorage (not with store(), which only lasts for the
// session) because people come back to it over several days or weeks. It isn't kept
// in the timeline, since the guide can be used before there is one.
const archiveChecklistKey = 'archive_checklist';

function loadArchiveChecklist() {
	try {
		return JSON.parse(localStorage.getItem(archiveChecklistKey)) || {};
	} catch {
		return {};
	}
}

function renderDownloadBy(row) {
	const ready = $('[name=ready]', row).value;
	const days = Number(row.dataset.days);
	$('.download-by', row).innerText = ready && days
		? luxon.DateTime.fromISO(ready).plus({ days }).toLocaleString(luxon.DateTime.DATE_MED)
		: '';
}

let guideDemos = [];

function guidePageMain() {
	guideDemos = [...$$('.guide-demo')].map(el => new ArchiveDemo(el, archiveDemos[el.dataset.demoOf]));

	// without a finished timeline, most of the app can't be used yet, so
	// only offer the way back to setup
	const timelineReady = Boolean(tlz.openRepos[0]?.owner);
	$('header.application-bar').classList.toggle('d-none', !timelineReady);
	$('.guide-back').classList.toggle('d-none', timelineReady);
	$('.guide-needs-timeline').classList.toggle('d-none', !timelineReady);

	const saved = loadArchiveChecklist();
	for (const row of $$('#archive-checklist tbody tr')) {
		const entry = saved[row.dataset.archive] || {};
		$('[name=asked]', row).value = entry.asked || '';
		$('[name=ready]', row).value = entry.ready || '';
		$('[name=done]', row).checked = entry.done === true;
		renderDownloadBy(row);
	}
}

on('change', '#archive-checklist input', event => {
	const row = event.target.closest('tr');
	const saved = loadArchiveChecklist();
	saved[row.dataset.archive] = {
		asked: $('[name=asked]', row).value,
		ready: $('[name=ready]', row).value,
		done: $('[name=done]', row).checked
	};
	localStorage.setItem(archiveChecklistKey, JSON.stringify(saved));
	renderDownloadBy(row);
});

// a demo shouldn't keep playing on a tab that nobody can see
on('hidden.bs.tab', '.archive-guide [data-bs-toggle=tab]', () => guideDemos.forEach(demo => demo.pause()));

on('click', '#print-guide', () => window.print());

on('click', '.archive-guide [data-handout]', event => printHandout([event.target.closest('[data-handout]').dataset.handout]));
