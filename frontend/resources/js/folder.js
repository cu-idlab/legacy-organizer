// The page for adding a folder that someone put together
// themselves, as opposed to a download from a platform.

let folderPoll; // the timer for checking on the job that is adding a folder
let addedFolders = []; // the folders that are in the archive already

tlz.pageControllers["/pages/folder.html"] = {
	async render() {
		// pick up where we left off if one is being added
		let jobs = [];
		try {
			jobs = await app.Jobs({ repo_id: tlz.openRepos[0].instance_id, most_recent: 20 });
		} catch {
			// this is an error when there has never been a job, which is
			// so when this folder is the first thing in the archive
		}
		const active = jobs.find(job => isPersonalFolderJob(job) && ["queued", "started", "paused"].includes(job.state));
		if (active) {
			watchFolderJob(active.id);
		} else {
			await showFolderStart();
		}
	},
	unload() {
		clearTimeout(folderPoll);
		folderPoll = null;
	}
};

function isPersonalFolderJob(job) {
	if (job.type != "import" || !job.config) {
		return false;
	}
	const config = typeof job.config == "string" ? JSON.parse(job.config) : job.config;
	return config.plan?.files?.[0]?.data_source_name == "personal_folder";
}

function showFolderPhase(phase) {
	for (const name of ["start", "review", "progress", "done"]) {
		$(`#folder-${name}`).classList.toggle("d-none", name != phase);
	}
}

const folderNumber = (n, one, many) => `${n.toLocaleString()} ${n == 1 ? one : many}`;

function folderList(lines) {
	const list = document.createElement('ul');
	list.classList.add('mb-0');
	list.append(...lines.map(line => {
		const li = document.createElement('li');
		li.append(line);
		return li;
	}));
	return list;
}

function folderParagraph(text) {
	const p = document.createElement('p');
	p.innerText = text;
	return p;
}

// folderDetails makes a list of files that is closed at first. The
// paths are only the first ones if there are more than a few hundred.
function folderDetails(summary, { count, paths }) {
	const details = document.createElement('details');
	const summaryElem = document.createElement('summary');
	summaryElem.innerText = summary;
	const lines = [...paths];
	if (count > paths.length) {
		lines.push(`and ${(count - paths.length).toLocaleString()} more`);
	}
	details.append(summaryElem, folderList(lines));
	return details;
}

async function showFolderStart(error) {
	showFolderPhase("start");
	$('#folder-choose-error').innerText = error || "";
	$('#folder-choose button[type=submit]').disabled = false;
	try {
		addedFolders = await app.PersonalFolders(tlz.openRepos[0].instance_id);
		$('#folder-list')?.classList.toggle("d-none", !addedFolders.length);
		$('#folder-list ul')?.replaceChildren(...folderList(addedFolders.map(folder =>
			`${folder.name} (${folderNumber(folder.files, "file", "files")})`)).children);
	} catch (e) {
		console.error("listing personal folders:", e);
	}
}

const folderSkipReasons = {
	export: "Downloads from Google, Facebook, Instagram, or Apple. To add these, use Import, then Files on computer, so that their dates and albums are understood",
	library: "Libraries of apps like Apple Photos. To add the photos in one, export them from the app to a folder first",
	archive: "Archives, and packages made from one",
	program: "Programs and installers",
	shortcut: "Shortcuts, which only point to something kept somewhere else",
	empty: "Files with nothing in them",
	unreadable: "Files and folders that this computer would not open"
};

function showFolderReview(path, { name, contents }) {
	$('#folder-review-path').innerText = path;
	$('#folder-name').value = name;
	$('#folder-add-error').innerText = "";

	const lines = [
		contents.photos && folderNumber(contents.photos, "photo", "photos"),
		contents.videos && folderNumber(contents.videos, "video", "videos"),
		contents.audio && folderNumber(contents.audio, "recording", "recordings"),
		contents.documents && folderNumber(contents.documents, "document or other file", "documents and other files")
	].filter(Boolean);
	if (lines.length) {
		const parts = [folderList(lines), folderParagraph(`About ${humanizeBytes(contents.bytes)} in all. Your archive needs that much free space.`)];
		parts[1].classList.add("mt-3", "mb-0");
		if (contents.zipped) {
			parts.push(folderParagraph(contents.zipped == 1
				? "One of them is a zip file. It is kept as it is, so you will not see what is inside it in your archive. To change that, unzip it first."
				: `${contents.zipped.toLocaleString()} of them are zip files. They are kept as they are, so you will not see what is inside them in your archive. To change that, unzip them first.`));
			parts[2].classList.add("mt-3", "mb-0");
		}
		$('#folder-contents').replaceChildren(...parts);
	} else {
		$('#folder-contents').replaceChildren(folderParagraph("Nothing. There are no files in this folder that can be added."));
	}
	$('#folder-add button[type=submit]').disabled = !lines.length;

	const skipped = Object.keys(folderSkipReasons).filter(reason => contents.skipped[reason]);
	$('#folder-skipped').classList.toggle("d-none", !skipped.length);
	$('#folder-skipped .card-body > div').replaceChildren(folderList(skipped.map(reason =>
		folderDetails(`${folderSkipReasons[reason]} (${contents.skipped[reason].count.toLocaleString()})`, contents.skipped[reason]))));

	noteSameFolderName();
	showFolderPhase("review");
	$('#folder-review h2').focus();
}

function noteSameFolderName() {
	const name = $('#folder-name').value.trim();
	const exists = addedFolders.some(folder => folder.name == name);
	$('#folder-same-name').classList.toggle("d-none", !exists);
	$('#folder-same-name').innerText = exists
		? `Your archive already has a folder called “${name}”. If this is the same one, only what is new will be added. If it is not, please give it another name.`
		: "";
}

function watchFolderJob(jobID) {
	const repoID = tlz.openRepos[0].instance_id;
	clearTimeout(folderPoll);
	showFolderPhase("progress");
	$('#folder-cancel').disabled = false;
	$('#folder-cancel').dataset.jobId = jobID;
	setFolderProgress("Getting ready", 0);

	const check = async () => {
		let job;
		try {
			job = (await app.Jobs({ repo_id: repoID, job_ids: [jobID] }))?.[0];
		} catch (e) {
			console.error("checking on folder:", e);
		}
		if (folderPoll !== timer) {
			return; // left the page while waiting
		}
		const done = Math.min(job?.progress || 0, job?.total || 0);
		switch (job?.state) {
		case "succeeded":
			await showFolderDone(repoID, jobID);
			return;
		case "failed":
			await showFolderStart("Something went wrong, so not everything was added. Please add the folder again. What is in your archive already will not be added twice.");
			return;
		case "aborted":
		case "interrupted":
			await showFolderStart("You stopped before everything was added. To add the rest, add the folder again. What is in your archive already will not be added twice.");
			return;
		case "paused":
			setFolderProgress("Paused", job.total ? done / job.total : 0);
			break;
		case "started":
			setFolderProgress("Adding files", job.total ? done / job.total : 0);
			break;
		}
		folderPoll = timer = setTimeout(check, 1000);
	};
	let timer = folderPoll = setTimeout(check, 300);
}

function setFolderProgress(message, fraction) {
	if ($('#folder-message').innerText != message) {
		$('#folder-message').innerText = message;
	}
	const percent = Math.min(100, Math.floor(fraction * 100));
	$('#folder-bar').style.width = `${percent}%`;
	$('#folder-bar').setAttribute("aria-valuenow", percent);
}

async function showFolderDone(repoID, jobID) {
	let result;
	try {
		result = await app.PersonalFolderResult(repoID, jobID);
	} catch (e) {
		await showFolderStart(e?.error?.message || "The folder was added, but what is in it could not be counted.");
		return;
	}
	if (!$('#folder-done')) {
		return; // left the page while waiting
	}

	const parts = [];
	if (result.added || !result.already) {
		parts.push(folderParagraph(`${folderNumber(result.added, "file was", "files were")} added.`));
	}
	if (result.already) {
		parts.push(folderParagraph(`${folderNumber(result.already, "file was", "files were")} in your archive already, so ${result.already == 1 ? "it was" : "they were"} not added again.`));
	}
	if (result.deleted) {
		parts.push(folderParagraph(`${folderNumber(result.deleted, "file was", "files were")} not added because you deleted ${result.deleted == 1 ? "it" : "them"} from your archive before.`));
	}
	if (result.failed.count) {
		const alert = document.createElement('div');
		alert.classList.add('alert', 'alert-warning', 'd-block', 'fs-3');
		alert.append(
			folderParagraph(`${folderNumber(result.failed.count, "file", "files")} could not be added. ${result.failed.count == 1 ? "It" : "They"} may be damaged, or kept online and not on this computer. Try opening ${result.failed.count == 1 ? "it" : "one"} yourself, then add the folder again.`),
			folderDetails("Show the list", result.failed));
		parts.push(alert);
	}
	if (result.undated) {
		parts.push(folderParagraph(`${folderNumber(result.undated, "file has", "files have")} no date, because nothing in the file or its name says when it is from. ${result.undated == 1 ? "It is" : "They are"} kept in the folder, without a date, instead of being given a wrong one.`));
	}
	if (result.unplugged) {
		parts.push(folderParagraph("The folder could not be opened afterward to check that everything was added. If it is on a USB drive, plug it in and add the folder again to be sure. Nothing will be added twice."));
	}
	$('#folder-result').replaceChildren(...parts);
	$('#folder-done h2').innerText = result.failed.count
		? `Most of “${result.name}” is in your archive`
		: `“${result.name}” is in your archive`;
	if (result.failed.count && !result.added && !result.already) {
		$('#folder-done h2').innerText = `“${result.name}” could not be added`;
	}
	showFolderPhase("done");
	$('#folder-done h2').focus();
}

on('show.bs.modal', '#modal-own-folder', async event => {
	const filePicker = await newFilePicker("personal-folder", { only_dirs: true });
	filePicker.classList.add('fw-normal');
	$('.modal-body', event.target).replaceChildren(filePicker);
});

on('click', '#select-own-folder', () => {
	const picker = $('#modal-own-folder .file-picker');
	const folder = picker.selected()[0] || $('.file-picker-path', picker).value;
	if (folder) {
		$('#folder-path').value = folder;
	}
});

on('submit', '#folder-choose', async event => {
	event.preventDefault();
	const path = $('#folder-path').value.trim();
	const button = $('#folder-choose button[type=submit]');
	$('#folder-choose-error').innerText = "";
	button.disabled = true;
	button.innerText = "Looking…";
	try {
		const checked = await app.CheckPersonalFolder(tlz.openRepos[0].instance_id, path);
		if ($('#folder-review')) {
			showFolderReview(path, checked);
		}
	} catch (e) {
		if ($('#folder-choose-error')) {
			$('#folder-choose-error').innerText = e?.error?.message || "Something went wrong. Please try again.";
		}
	}
	button.disabled = false;
	button.innerText = "Look inside";
});

on('input', '#folder-name', () => noteSameFolderName());

on('submit', '#folder-add', async event => {
	event.preventDefault();
	const button = $('#folder-add button[type=submit]');
	button.disabled = true;
	$('#folder-add-error').innerText = "";
	try {
		const { job_id } = await app.AddPersonalFolder(tlz.openRepos[0].instance_id, $('#folder-path').value.trim(), $('#folder-name').value);
		watchFolderJob(job_id);
	} catch (e) {
		$('#folder-add-error').innerText = e?.error?.message || "Something went wrong. Please try again.";
	}
	button.disabled = false;
});

on('click', '#folder-cancel', async event => {
	event.target.disabled = true;
	await app.CancelJobs(tlz.openRepos[0].instance_id, [Number(event.target.dataset.jobId)]);
});

on('click', '#folder-back, #folder-again', () => {
	$('#folder-path').value = "";
	showFolderStart();
});
