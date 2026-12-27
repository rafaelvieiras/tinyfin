import { test, expect, type Page } from '@playwright/test';
import { login, PASSWORD, TINYFIN_URL, USERNAME } from './fixtures';

// Transcoding page UI (docs/07): the stock jellyfin-web dashboard page must
// reflect the encoding configuration and the reference's hardware controls.
// The matrix below is the same codec x accelerator table the server honours
// (docs/07, playback.hls.R25), so a checkbox that appears here is a decoder
// the server can actually select, and a field that appears only for one
// accelerator is the one that accelerator uses.

type AccelCase = {
	label: string;
	codecs: string[];
	tenBit: boolean;
	rext: boolean;
	hardwareEncoding: boolean;
	toneMapping: boolean;
	vppToneMapping: boolean;
	videoToolboxToneMapping: boolean;
	enhancedNvdec: boolean;
	nativeDecoder: boolean;
	lowPowerEncoders: boolean;
	deviceField?: string;
};

const ACCELERATORS: Record<string, AccelCase> = {
	none: {
		label: 'None',
		codecs: [],
		tenBit: false,
		rext: false,
		hardwareEncoding: false,
		toneMapping: false,
		vppToneMapping: false,
		videoToolboxToneMapping: false,
		enhancedNvdec: false,
		nativeDecoder: false,
		lowPowerEncoders: false,
	},
	amf: {
		label: 'AMD AMF',
		codecs: ['H264', 'HEVC', 'MPEG2', 'VC1', 'VP9', 'AV1'],
		tenBit: true,
		rext: false,
		hardwareEncoding: true,
		toneMapping: true,
		vppToneMapping: false,
		videoToolboxToneMapping: false,
		enhancedNvdec: false,
		nativeDecoder: false,
		lowPowerEncoders: false,
	},
	nvenc: {
		label: 'Nvidia NVENC',
		codecs: ['H264', 'HEVC', 'MPEG2', 'MPEG4', 'VC1', 'VP8', 'VP9', 'AV1'],
		tenBit: true,
		rext: true,
		hardwareEncoding: true,
		toneMapping: true,
		vppToneMapping: false,
		videoToolboxToneMapping: false,
		enhancedNvdec: true,
		nativeDecoder: false,
		lowPowerEncoders: false,
	},
	qsv: {
		label: 'Intel Quicksync (QSV)',
		codecs: ['H264', 'HEVC', 'MPEG2', 'VC1', 'VP8', 'VP9', 'AV1'],
		tenBit: true,
		rext: true,
		hardwareEncoding: true,
		toneMapping: true,
		vppToneMapping: true,
		videoToolboxToneMapping: false,
		enhancedNvdec: false,
		nativeDecoder: true,
		lowPowerEncoders: true,
		deviceField: 'QsvDevice',
	},
	vaapi: {
		label: 'Video Acceleration API (VAAPI)',
		codecs: ['H264', 'HEVC', 'MPEG2', 'VC1', 'VP8', 'VP9', 'AV1'],
		tenBit: true,
		rext: true,
		hardwareEncoding: true,
		toneMapping: true,
		vppToneMapping: true,
		videoToolboxToneMapping: false,
		enhancedNvdec: false,
		nativeDecoder: false,
		lowPowerEncoders: true,
		deviceField: 'VaapiDevice',
	},
	rkmpp: {
		label: 'Rockchip MPP (RKMPP)',
		codecs: ['H264', 'HEVC', 'MPEG1', 'MPEG2', 'MPEG4', 'VP8', 'VP9', 'AV1'],
		tenBit: true,
		rext: false,
		hardwareEncoding: true,
		toneMapping: true,
		vppToneMapping: false,
		videoToolboxToneMapping: false,
		enhancedNvdec: false,
		nativeDecoder: false,
		lowPowerEncoders: false,
	},
	videotoolbox: {
		label: 'Apple VideoToolBox',
		codecs: ['H264', 'HEVC', 'VP8', 'VP9', 'AV1'],
		tenBit: false,
		rext: false,
		hardwareEncoding: true,
		toneMapping: true,
		vppToneMapping: false,
		videoToolboxToneMapping: true,
		enhancedNvdec: false,
		nativeDecoder: false,
		lowPowerEncoders: false,
	},
	v4l2m2m: {
		label: 'Video4Linux2 (V4L2)',
		codecs: ['H264'],
		tenBit: false,
		rext: false,
		hardwareEncoding: true,
		toneMapping: false,
		vppToneMapping: false,
		videoToolboxToneMapping: false,
		enhancedNvdec: false,
		nativeDecoder: false,
		lowPowerEncoders: false,
	},
};

const ALL_CODECS = ['H264', 'HEVC', 'MPEG1', 'MPEG2', 'MPEG4', 'VC1', 'VP8', 'VP9', 'AV1'];

async function selectAccelerator(page: Page, label: string) {
	const combo = page.getByRole('combobox', { name: /Hardware acceleration/i }).first();
	await combo.click();
	await page.getByRole('option', { name: label, exact: true }).click();
}

async function apiToken(request: import('@playwright/test').APIRequestContext) {
	const response = await request.post(`${TINYFIN_URL}/Users/AuthenticateByName`, {
		headers: {
			Authorization: 'MediaBrowser Client="e2e", Device="transcoding-ui", DeviceId="e2e-transcoding-ui", Version="1.0"',
		},
		data: { Username: USERNAME, Pw: PASSWORD },
	});
	expect(response.status()).toBe(200);
	const body = await response.json();
	expect(body.AccessToken).toBeTruthy();
	return body.AccessToken as string;
}

async function getEncoding(request: import('@playwright/test').APIRequestContext, token: string) {
	const response = await request.get(`${TINYFIN_URL}/System/Configuration/encoding`, {
		headers: { Authorization: `MediaBrowser Token="${token}"` },
	});
	expect(response.status()).toBe(200);
	return response.json();
}

async function restoreDefaults(request: import('@playwright/test').APIRequestContext, token: string) {
	const response = await request.post(`${TINYFIN_URL}/System/Configuration/encoding`, {
		headers: { Authorization: `MediaBrowser Token="${token}"` },
		data: { HardwareAccelerationType: 'none' },
	});
	expect(response.status()).toBe(204);
}

test.setTimeout(120_000);

test('transcoding page reflects every accelerator and saves hardware settings', async ({ page, request }) => {
	await login(page);
	await page.goto('/#/dashboard/playback/transcoding');
	await expect(page.locator('#encodingSettingsPage')).toBeVisible({ timeout: 30_000 });
	await expect(page.getByRole('heading', { name: 'Transcoding', exact: true })).toBeVisible();

	const token = await apiToken(request);
	try {
		for (const [value, expected] of Object.entries(ACCELERATORS)) {
			await selectAccelerator(page, expected.label);

			for (const codec of ALL_CODECS) {
				const box = page.getByRole('checkbox', { name: codec, exact: true });
				if (expected.codecs.includes(codec)) {
					await expect(box, `${value} should expose ${codec}`).toBeVisible();
				} else {
					await expect(box, `${value} should not expose ${codec}`).toHaveCount(0);
				}
			}

			await expect(page.getByRole('checkbox', { name: 'HEVC 10bit', exact: true })).toHaveCount(expected.tenBit ? 1 : 0);
			await expect(page.getByRole('checkbox', { name: 'VP9 10bit', exact: true })).toHaveCount(expected.tenBit ? 1 : 0);
			await expect(page.getByRole('checkbox', { name: 'HEVC RExt 8/10bit', exact: true })).toHaveCount(expected.rext ? 1 : 0);
			await expect(page.getByRole('checkbox', { name: 'HEVC RExt 12bit', exact: true })).toHaveCount(expected.rext ? 1 : 0);
			await expect(page.getByRole('checkbox', { name: 'Enable hardware encoding', exact: true })).toHaveCount(expected.hardwareEncoding ? 1 : 0);
			await expect(page.getByRole('checkbox', { name: 'Enable enhanced NVDEC decoder', exact: true })).toHaveCount(expected.enhancedNvdec ? 1 : 0);
			await expect(page.getByRole('checkbox', { name: 'Prefer OS native DXVA or VA-API hardware decoders', exact: true })).toHaveCount(expected.nativeDecoder ? 1 : 0);
			await expect(page.getByRole('checkbox', { name: 'Enable Intel Low-Power H.264 hardware encoder', exact: true })).toHaveCount(expected.lowPowerEncoders ? 1 : 0);
			await expect(page.getByRole('checkbox', { name: 'Enable Intel Low-Power HEVC hardware encoder', exact: true })).toHaveCount(expected.lowPowerEncoders ? 1 : 0);
			await expect(page.getByRole('checkbox', { name: 'Enable Tone mapping', exact: true })).toHaveCount(expected.toneMapping ? 1 : 0);
			await expect(page.getByRole('checkbox', { name: 'Enable VPP Tone mapping', exact: true })).toHaveCount(expected.vppToneMapping ? 1 : 0);
			await expect(page.getByRole('checkbox', { name: 'Enable VideoToolbox Tone mapping', exact: true })).toHaveCount(expected.videoToolboxToneMapping ? 1 : 0);

			if (expected.deviceField) {
				await expect(page.locator(`input[name="${expected.deviceField}"]`)).toBeVisible();
			} else {
				await expect(page.locator('input[name="VaapiDevice"]')).toHaveCount(0);
				await expect(page.locator('input[name="QsvDevice"]')).toHaveCount(0);
			}

			if (expected.codecs.includes('H264')) {
				await expect(page.getByRole('checkbox', { name: 'H264', exact: true })).toBeChecked();
			}
			if (expected.codecs.includes('VC1')) {
				await expect(page.getByRole('checkbox', { name: 'VC1', exact: true })).toBeChecked();
			}
			if (expected.tenBit) {
				await expect(page.getByRole('checkbox', { name: 'HEVC 10bit', exact: true })).toBeChecked();
				await expect(page.getByRole('checkbox', { name: 'VP9 10bit', exact: true })).toBeChecked();
			}
			if (expected.hardwareEncoding) {
				await expect(page.getByRole('checkbox', { name: 'Enable hardware encoding', exact: true })).toBeChecked();
			}
		}

		// Save a non-default hardware configuration through the page and check
		// the state outside it: the API returns it, and a reload renders it.
		await selectAccelerator(page, ACCELERATORS.qsv.label);
		await page.locator('input[name="QsvDevice"]').fill('/dev/dri/renderD129');
		await page.getByRole('checkbox', { name: 'Prefer OS native DXVA or VA-API hardware decoders', exact: true }).uncheck();
		await page.getByRole('checkbox', { name: 'HEVC', exact: true }).check();
		await page.getByRole('checkbox', { name: 'VC1', exact: true }).uncheck();
		await page.getByRole('checkbox', { name: 'HEVC RExt 8/10bit', exact: true }).check();
		await page.getByRole('checkbox', { name: 'Enable hardware encoding', exact: true }).uncheck();
		await page.getByRole('checkbox', { name: 'Enable Intel Low-Power H.264 hardware encoder', exact: true }).check();
		await page.getByRole('checkbox', { name: 'Enable Intel Low-Power HEVC hardware encoder', exact: true }).check();
		await page.getByRole('checkbox', { name: 'Enable Tone mapping', exact: true }).check();
		await page.getByRole('checkbox', { name: 'Enable VPP Tone mapping', exact: true }).check();
		// The page sends every numeric input it edits as a DOM string; the save
		// must still accept the section and store the numbers.
		await page.locator('input[name="VppTonemappingBrightness"]').fill('18.5');
		await page.locator('input[name="VppTonemappingContrast"]').fill('1.25');
		await page.locator('input[name="TonemappingDesat"]').fill('2.5');
		await page.locator('input[name="TonemappingPeak"]').fill('120');
		await page.locator('input[name="TonemappingParam"]').fill('0.5');
		await page.locator('input[name="MaxMuxingQueueSize"]').fill('1024');
		await page.locator('input[name="H264Crf"]').fill('20');
		await page.getByRole('combobox', { name: /Transcoding thread count/i }).first().click();
		await page.getByRole('option', { name: '2', exact: true }).click();
		await page.getByRole('button', { name: 'Save', exact: true }).click();
		// Saving opens the stock warning dialog before the save is reflected.
		await expect(page.getByRole('dialog', { name: 'Hardware Acceleration' })).toBeVisible();
		await page.getByRole('button', { name: 'Got It', exact: true }).click();
		await expect(page.getByRole('alert')).toContainText('Settings saved.', { timeout: 15_000 });

		const saved = await getEncoding(request, token);
		expect(saved.HardwareAccelerationType).toBe('qsv');
		expect(saved.QsvDevice).toBe('/dev/dri/renderD129');
		expect(saved.PreferSystemNativeHwDecoder).toBe(false);
		expect(saved.HardwareDecodingCodecs).toEqual(expect.arrayContaining(['h264', 'hevc']));
		expect(saved.HardwareDecodingCodecs).not.toContain('vc1');
		expect(saved.EnableDecodingColorDepth10HevcRext).toBe(true);
		expect(saved.EnableHardwareEncoding).toBe(false);
		expect(saved.EnableIntelLowPowerH264HwEncoder).toBe(true);
		expect(saved.EnableIntelLowPowerHevcHwEncoder).toBe(true);
		expect(saved.EnableTonemapping).toBe(true);
		expect(saved.EnableVppTonemapping).toBe(true);
		expect(saved.VppTonemappingBrightness).toBe(18.5);
		expect(saved.VppTonemappingContrast).toBe(1.25);
		expect(saved.TonemappingDesat).toBe(2.5);
		expect(saved.TonemappingPeak).toBe(120);
		expect(saved.TonemappingParam).toBe(0.5);
		expect(saved.MaxMuxingQueueSize).toBe(1024);
		expect(saved.H264Crf).toBe(20);
		expect(saved.EncodingThreadCount).toBe(2);

		await page.reload();
		await expect(page.locator('#encodingSettingsPage')).toBeVisible({ timeout: 30_000 });
		await expect(page.getByRole('combobox', { name: /Hardware acceleration/i }).first()).toContainText(ACCELERATORS.qsv.label);
		await expect(page.locator('input[name="QsvDevice"]')).toHaveValue('/dev/dri/renderD129');
		await expect(page.getByRole('checkbox', { name: 'Prefer OS native DXVA or VA-API hardware decoders', exact: true })).not.toBeChecked();
		await expect(page.getByRole('checkbox', { name: 'HEVC', exact: true })).toBeChecked();
		await expect(page.getByRole('checkbox', { name: 'VC1', exact: true })).not.toBeChecked();
		await expect(page.getByRole('checkbox', { name: 'HEVC RExt 8/10bit', exact: true })).toBeChecked();
		await expect(page.getByRole('checkbox', { name: 'Enable hardware encoding', exact: true })).not.toBeChecked();
		await expect(page.getByRole('checkbox', { name: 'Enable Intel Low-Power H.264 hardware encoder', exact: true })).toBeChecked();
		await expect(page.getByRole('checkbox', { name: 'Enable Intel Low-Power HEVC hardware encoder', exact: true })).toBeChecked();
		await expect(page.getByRole('checkbox', { name: 'Enable Tone mapping', exact: true })).toBeChecked();
		await expect(page.getByRole('checkbox', { name: 'Enable VPP Tone mapping', exact: true })).toBeChecked();
		await expect(page.locator('input[name="VppTonemappingBrightness"]')).toHaveValue('18.5');
		await expect(page.locator('input[name="VppTonemappingContrast"]')).toHaveValue('1.25');
		await expect(page.locator('input[name="TonemappingDesat"]')).toHaveValue('2.5');
		await expect(page.locator('input[name="TonemappingPeak"]')).toHaveValue('120');
		await expect(page.locator('input[name="TonemappingParam"]')).toHaveValue('0.5');
		await expect(page.locator('input[name="MaxMuxingQueueSize"]')).toHaveValue('1024');
		await expect(page.locator('input[name="H264Crf"]')).toHaveValue('20');
		await expect(page.getByRole('combobox', { name: /Transcoding thread count/i }).first()).toContainText('2');
	} finally {
		await restoreDefaults(request, token);
	}
});

test.describe('mobile', () => {
	test.use({ viewport: { width: 390, height: 844 } });

	test('transcoding page hardware controls stay responsive', async ({ page }) => {
		await login(page);
		await page.goto('/#/dashboard/playback/transcoding');
		await expect(page.locator('#encodingSettingsPage')).toBeVisible({ timeout: 30_000 });
		await selectAccelerator(page, ACCELERATORS.nvenc.label);
		await expect(page.getByRole('checkbox', { name: 'Enable enhanced NVDEC decoder', exact: true })).toBeVisible();
		await expect(page.getByRole('checkbox', { name: 'HEVC RExt 12bit', exact: true })).toBeVisible();
		const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
		expect(overflow).toBeLessThanOrEqual(1);
	});
});
