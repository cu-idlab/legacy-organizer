// The page for making a package of everything, to keep or to hand to someone else.

let packagePoll; // the timer for checking on the job that is making the package

tlz.pageControllers["/pages/package.html"] = {
	async render() {
		// pick up where we left off if one is being made
		const jobs = await app.Jobs({ repo_id: tlz.openRepos[0].instance_id, most_recent: 20 });
		const active = jobs?.find(job => job.type == "handoff" && ["queued", "started", "paused"].includes(job.state));
		if (active) {
			watchPackageJob(active.id);
		} else {
			await showPackageStart();
		}
	},
	unload() {
		clearTimeout(packagePoll);
		packagePoll = null;
	}
};

function showPackagePhase(phase) {
	for (const name of ["start", "progress", "done"]) {
		$(`#package-${name}`).classList.toggle("d-none", name != phase);
	}
}

async function showPackageStart(error) {
	showPackagePhase("start");
	$('#package-error').innerText = error || "";
	try {
		const { info } = await app.HandoffInfo(tlz.openRepos[0].instance_id);
		const elem = $('#package-contents');
		if (!elem) {
			return; // left the page while waiting
		}
		elem.replaceChildren(packageContentsList(info));
		$('#package-form').classList.toggle("d-none", packageIsEmpty(info));
	} catch (e) {
		console.error("counting what goes in the package:", e);
		$('#package-contents')?.replaceChildren("This could not be counted right now. You can still make the package.");
	}
}

function packageIsEmpty(info) {
	return !info.sources?.length;
}

function packageContentsList(info) {
	if (packageIsEmpty(info)) {
		const p = document.createElement('p');
		p.innerText = "Your archive is empty. Import some files first.";
		return p;
	}
	const number = (n, one, many) => n ? `${n.toLocaleString()} ${n == 1 ? one : many}` : null;
	const lines = [
		number(info.photos, "photo", "photos"),
		number(info.videos, "video", "videos"),
		number(info.audio, "recording", "recordings"),
		number(info.albums, "album", "albums"),
		info.folders && `${number(info.folder_files, "file", "files")} in ${number(info.folders, "folder", "folders")} that you added`,
		number(info.posts, "post", "posts"),
		info.messages && `${number(info.messages, "message", "messages")} in ${number(info.conversations, "conversation", "conversations")}`,
		number(info.emails, "email", "emails"),
		number(info.people, "person", "people"),
		number(info.other + info.places, "other record", "other records"),
		info.files && `${number(info.files, "original file", "original files")}, about ${humanizeBytes(info.file_bytes)}`
	].filter(Boolean);
	const list = document.createElement('ul');
	list.classList.add('mb-0');
	list.append(...lines.map(line => {
		const li = document.createElement('li');
		li.innerText = line;
		return li;
	}));
	return list;
}

function watchPackageJob(jobID) {
	const repoID = tlz.openRepos[0].instance_id;
	clearTimeout(packagePoll);
	showPackagePhase("progress");
	$('#package-cancel').disabled = false;
	$('#package-cancel').dataset.jobId = jobID;
	setPackageProgress("Getting ready", 0);

	const check = async () => {
		let job;
		try {
			job = (await app.Jobs({ repo_id: repoID, job_ids: [jobID] }))?.[0];
		} catch (e) {
			console.error("checking on package:", e);
		}
		if (packagePoll !== timer) {
			return; // left the page while waiting
		}
		switch (job?.state) {
		case "succeeded":
			await showPackageDone(repoID, jobID);
			return;
		case "failed":
			await showPackageStart(job.message || "Something went wrong, so the package was not finished.");
			return;
		case "aborted":
		case "interrupted":
			await showPackageStart("The package was canceled. Nothing was saved.");
			return;
		case "paused":
			setPackageProgress("Paused", job.total ? job.progress / job.total : 0);
			break;
		case "started":
			setPackageProgress(job.message || "Getting ready", job.total ? (job.progress || 0) / job.total : 0);
			break;
		}
		packagePoll = timer = setTimeout(check, 1000);
	};
	let timer = packagePoll = setTimeout(check, 300);
}

function setPackageProgress(message, fraction) {
	if ($('#package-message').innerText != message) {
		$('#package-message').innerText = message;
	}
	const percent = Math.min(100, Math.floor(fraction * 100));
	$('#package-bar').style.width = `${percent}%`;
	$('#package-bar').setAttribute("aria-valuenow", percent);
}

async function showPackageDone(repoID, jobID) {
	try {
		const { folder, info } = await app.HandoffResult(repoID, jobID);
		if (!$('#package-done')) {
			return;
		}
		$('#package-folder').innerText = folder;
		const notes = [];
		if (info.missing_files?.length) {
			notes.push(`The downloads you imported mention ${info.missing_files.length.toLocaleString()} ${info.missing_files.length == 1 ? "file" : "files"} that your archive does not have, so the package doesn't have ${info.missing_files.length == 1 ? "it" : "them"} either.`);
		}
		if (info.damaged_files?.length) {
			notes.push(`${info.damaged_files.length.toLocaleString()} ${info.damaged_files.length == 1 ? "file has" : "files have"} changed since being imported and may be damaged.`);
		}
		if (notes.length) {
			notes.push(`The page "About this archive" in the package has the list.`);
		}
		$('#package-result').replaceChildren(...notes.map(note => {
			const p = document.createElement('p');
			p.innerText = note;
			return p;
		}));
		showPackagePhase("done");
		$('#package-done h2').focus();
	} catch (e) {
		await showPackageStart(e?.error?.message || "The package could not be opened.");
	}
}

on('show.bs.modal', '#modal-package-folder', async event => {
	const filePicker = await newFilePicker("package", { only_dirs: true });
	filePicker.classList.add('fw-normal');
	$('.modal-body', event.target).replaceChildren(filePicker);
});

on('click', '#select-package-folder', () => {
	const picker = $('#modal-package-folder .file-picker');
	const folder = picker.selected()[0] || $('.file-picker-path', picker).value;
	if (folder) {
		$('#package-destination').value = folder;
	}
});

on('submit', '#package-form', async event => {
	event.preventDefault();
	$('#package-error').innerText = "";
	try {
		const { job_id } = await app.CreateHandoffPackage(tlz.openRepos[0].instance_id, $('#package-destination').value.trim());
		watchPackageJob(job_id);
	} catch (e) {
		$('#package-error').innerText = e?.error?.message || "Something went wrong. Please try again.";
	}
});

on('click', '#package-cancel', async event => {
	event.target.disabled = true;
	await app.CancelJobs(tlz.openRepos[0].instance_id, [Number(event.target.dataset.jobId)]);
});

on('click', '#package-again', () => showPackageStart());
