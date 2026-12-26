// Printed steps for people who would rather follow the archive guide on paper. Each step
// is one instruction with a picture of what to click, taken from the demos in
// guide-demos.js, so the pictures and the demos can't drift apart.

const handoutPictureScale = 2 / 3;

// a still picture of one moment in a demo, just before the click
function handoutPicture(demo, beat) {
	demo.time = beat.type ? beat.end - 1 : beat.start + ArchiveDemo.click - 1;
	demo.render();

	const stage = demo.stage.cloneNode(true);
	$$('.demo-screen:not(.d-block), .demo-caption, .demo-note, .demo-ripple', stage).forEach(el => el.remove());
	stage.style.transform = `scale(${handoutPictureScale})`;

	const picture = document.createElement('div');
	picture.className = 'handout-picture';
	if (beat.screen === 'blank') picture.classList.add('handout-picture-address');
	picture.append(stage);
	return picture;
}

function handoutSteps(name) {
	const { title, covers, wait, warning, write, steps } = archiveDemos[name];
	const page = document.createElement('section');
	page.innerHTML = `
		<h1>${title}</h1>
		<p>${covers}</p>
		<p><b>How long it takes.</b> ${wait}</p>
		${warning ? `<div class="handout-box"><b>Please note.</b> ${warning}</div>` : ''}
		<div class="handout-box">
			<b>Before you start</b>
			<ul>
				<li>Use a computer, not a phone or tablet.</li>
				<li>Have your password ready, and keep your phone nearby.</li>
				<li>Do one step at a time, and check it off when it is done. You can stop and come back.</li>
				<li>The orange outline in each picture shows where to click.</li>
				<li>The pictures were drawn for this guide. Your screen may look a little different.</li>
			</ul>
		</div>
		<div class="handout-box">
			<b>If you get stuck</b>
			<p>These companies change their screens, so look for the same words in another place. If you cannot find them, it is not your fault. Stop there, write down what the screen says, and contact the clinic. Asking for a copy does not change or delete anything in your account.</p>
			Clinic phone or email:<div class="handout-line"></div>
		</div>`;

	// the demo is only needed to draw the pictures, and has to be on the page to be measured
	const workshop = document.createElement('div');
	workshop.className = 'handout-workshop';
	document.body.append(workshop);
	const demo = new ArchiveDemo(workshop, archiveDemos[name]);

	let part;
	steps.forEach((step, index) => {
		const stepPart = step.part || 'Ask for your copy';
		const el = document.createElement('div');
		el.className = 'handout-step';
		if (stepPart !== part && name !== 'messenger') {
			el.innerHTML = `<h2>${stepPart}</h2>`;
		}
		part = stepPart;
		el.insertAdjacentHTML('beforeend', `
			<div class="handout-instruction">
				<span class="handout-number">${index + 1}</span>
				<b>${step.caption}</b>
				<span class="handout-check">Done</span>
			</div>
			${step.more ? `<p>${step.more}</p>` : ''}`);

		const beats = demo.beats.filter(beat => beat.stepIndex === index);
		el.append(handoutPicture(demo, beats.find(beat => beat.picture) || beats.findLast(beat => beat.target) || beats.at(-1)));
		page.append(el);
	});
	demo.destroy();
	workshop.remove();

	page.insertAdjacentHTML('beforeend', `
		<div class="handout-box">
			<b>When your files have arrived</b>
			<ul>
				<li>Put them all in one folder that is easy to find.</li>
				<li>Do not open, unzip or rename them.</li>
				<li>Do not delete your account. This is only a copy.</li>
			</ul>
		</div>
		${write ? `<div class="handout-box">${write}<div class="handout-line"></div></div>` : ''}`);
	return page;
}

function handoutChecklist() {
	const rows = [['Google', 'About 7 days'], ['Facebook', '4 days'], ['Messenger private chats', 'Right away'], ['Apple', '14 days'], ['Instagram', '4 days']];
	const page = document.createElement('section');
	page.innerHTML = `
		<h1>My checklist</h1>
		<p>Write the date each time you ask for a copy, and again when the company tells you it is ready. If you miss the last day to download, nothing is lost. You just ask again.</p>
		<table>
			<thead><tr><th>Company</th><th>I asked on</th><th>It was ready on</th><th>Time I have to download it</th><th>I have every file</th></tr></thead>
			<tbody>${rows.map(([company, time]) => `<tr><th>${company}</th><td></td><td></td><td>${time}</td><td><span class="handout-check"></span></td></tr>`).join('')}</tbody>
		</table>
		<div class="handout-box">
			<b>Stay safe</b>
			<p>Only follow these steps for your own accounts. Never give your password or a code to anyone, including the clinic. If an email says your download is ready, but you did not ask for a copy, do not click on it.</p>
		</div>`;
	return page;
}

// names are those of the demos, or "checklist"
function makeHandout(names) {
	$('.handout')?.remove();
	const handout = document.createElement('div');
	handout.className = 'handout';
	handout.append(...names.map(name => name === 'checklist' ? handoutChecklist() : handoutSteps(name)));
	document.body.append(handout);
	return handout;
}

function printHandout(names) {
	const handout = makeHandout(names);
	window.addEventListener('afterprint', () => handout.remove(), { once: true });
	window.print();
}
