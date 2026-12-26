package googlephotos

import (
	"testing"
)

func TestDetermineMediaFilenameInArchive(t *testing.T) {
	fimp := new(FileImporter)

	for i, test := range []struct {
		inputJSONFilePath string
		inputMeta         mediaArchiveMetadata
		expect            string
	}{
		{
			inputJSONFilePath: "15250796_10158125619575157_1421325151866375198.json",
			inputMeta:         mediaArchiveMetadata{Title: "15250796_10158125619575157_1421325151866375198_o.jpg"},
			expect:            "15250796_10158125619575157_1421325151866375198_.jpg",
		},
		{
			inputJSONFilePath: "IMG_20161204_194948.jpg.supplemental-metadata.json",
			inputMeta:         mediaArchiveMetadata{Title: "IMG_20161204_194948.jpg"},
			expect:            "IMG_20161204_194948.jpg",
		},
		{
			inputJSONFilePath: "IMG_20160819_201122-01.jpeg.supplemental-metad.json",
			inputMeta:         mediaArchiveMetadata{Title: "IMG_20160819_201122-01.jpeg"},
			expect:            "IMG_20160819_201122-01.jpeg",
		},
		{
			inputJSONFilePath: "abcdefghijklmnopqrstu-vwxyzabcde-fghijklmnopqr.json",
			inputMeta:         mediaArchiveMetadata{Title: "abcdefghijklmnopqrstu-vwxyzabcde-fghijklmnopqrst-1.jpg"},
			expect:            "abcdefghijklmnopqrstu-vwxyzabcde-fghijklmnopqrs.jpg",
		},
		{
			inputJSONFilePath: "abcdefghijklmnopqrstu-vwxyzabcde-fghijklmnopqr(1).json",
			inputMeta:         mediaArchiveMetadata{Title: "abcdefghijklmnopqrstu-vwxyzabcde-fghijklmnopqrst-2.jpg"},
			expect:            "abcdefghijklmnopqrstu-vwxyzabcde-fghijklmnopqrs(1).jpg",
		},
		{
			inputJSONFilePath: "abcdefghijklmnopqrstu-vwxyzabcde-fghijklmnopqr(2).json",
			inputMeta:         mediaArchiveMetadata{Title: "abcdefghijklmnopqrstu-vwxyzabcde-fghijklmnopqrst-3.jpg"},
			expect:            "abcdefghijklmnopqrstu-vwxyzabcde-fghijklmnopqrs(2).jpg",
		},
		{
			// two photos with the same name, until 2024
			inputJSONFilePath: "IMG_1234.JPG(1).json",
			inputMeta:         mediaArchiveMetadata{Title: "IMG_1234.JPG"},
			expect:            "IMG_1234(1).JPG",
		},
		{
			// and since then
			inputJSONFilePath: "IMG_1234.HEIC.supplemental-metadata(1).json",
			inputMeta:         mediaArchiveMetadata{Title: "IMG_1234.HEIC"},
			expect:            "IMG_1234(1).HEIC",
		},
		{
			// the number is part of the original name
			inputJSONFilePath: "IMG_1234(1).JPG.json",
			inputMeta:         mediaArchiveMetadata{Title: "IMG_1234(1).JPG"},
			expect:            "IMG_1234(1).JPG",
		},
		{
			inputJSONFilePath: "Sam & Kim's day.jpg.json",
			inputMeta:         mediaArchiveMetadata{Title: "Sam & Kim's day.jpg"},
			expect:            "Sam _ Kim_s day.jpg",
		},
	} {
		if actual := fimp.determineMediaFilenameInArchive(test.inputJSONFilePath, test.inputMeta); actual != test.expect {
			t.Errorf("Test %d (json_filename=%q title_from_meta=%q): Expected '%s' but got '%s'",
				i, test.inputJSONFilePath, test.inputMeta.Title, test.expect, actual)
		}
	}
}

func TestExportIDFromArchiveFilename(t *testing.T) {
	fimp := new(FileImporter)

	for i, test := range []struct {
		input  string
		expect string
	}{
		{
			// pre-2025
			input:  "/foo/takeout-20240516T230250Z-003.zip/Takeout/Google Photos",
			expect: "takeout-20240516T230250Z",
		},
		{
			// 2025+
			input:  "/foo/takeout-20250921T1994402Z-3-009.zip/Takeout/Google Photos",
			expect: "takeout-20250921T1994402Z",
		},
	} {
		fimp.filename = test.input
		if actual := fimp.exportIDFromArchiveFilename(); actual != test.expect {
			t.Errorf("Test %d (filename=%q): Expected %q but got %q",
				i, test.input, test.expect, actual)
		}
	}
}
