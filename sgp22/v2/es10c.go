package sgp22

import "github.com/damonto/euicc-go/sgp22"

type (
	ProfileInfoListRequest  = sgp22.ProfileInfoListRequest[ProfileInfo, *ProfileInfo]
	ProfileInfoListResponse = sgp22.ProfileInfoListResponse[ProfileInfo, *ProfileInfo]
)
