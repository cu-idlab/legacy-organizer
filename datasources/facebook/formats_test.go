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

import (
	"testing"
	"time"

	"github.com/timelinize/timelinize/internal/formattest"
)

func TestFormats(t *testing.T) {
	// pages that don't name their time zone may be read in the one of this computer
	defer func(zone *time.Location) { time.Local = zone }(time.Local)
	time.Local = time.UTC

	formattest.Run(t, "facebook")
}
