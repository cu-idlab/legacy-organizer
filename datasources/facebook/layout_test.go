/*
	Timelinize
	Copyright (c) 2013 Matthew Holt

	This program is free software: you can redistribute it and/or modify
	it under the terms of the GNU Affero General Public License as published
	by the Free Software Foundation, either version 3 of the License, or
	(at your option) any later version.

	This program is distributed in the hope that it will be useful,
	but WITHOUT ANY WARRANTY; without even the implied warranty of
	MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
	GNU Affero General Public License for more details.

	You should have received a copy of the GNU Affero General Public License
	along with this program.  If not, see <https://www.gnu.org/licenses/>.
*/

package facebook

import "testing"

func TestFixString(t *testing.T) {
	for _, test := range []struct{ name, input, expect string }{
		{"plain", "porch", "porch"},
		{"wrong encoding", "caf\u00c3\u00a9 \u00f0\u009f\u0099\u0082", "café 🙂"},
		{"right encoding", "café", "café"},
		{"right encoding with emoji", "café 🙂", "café 🙂"},
	} {
		if actual := FixString(test.input); actual != test.expect {
			t.Errorf("%s: expected %q, got %q", test.name, test.expect, actual)
		}
	}
}
