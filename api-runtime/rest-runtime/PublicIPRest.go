// Cloud Control Manager's Rest Runtime of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// by CB-Spider Team, 2025.06.

package restruntime

import (
	cmrt "github.com/cloud-barista/cb-spider/api-runtime/common-runtime"
	cres "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"

	// REST API (echo)
	"net/http"
	"strconv"

	"github.com/labstack/echo/v4"
)

//================ PublicIP Handler

// PublicIPRegisterRequest represents the request body for registering a Public IP.
type PublicIPRegisterRequest struct {
	ConnectionName string `json:"ConnectionName" validate:"required" example:"aws-connection"`
	ReqInfo        struct {
		Name  string `json:"Name" validate:"required" example:"publicip-01"`
		CSPId string `json:"CSPId" validate:"required" example:"eipalloc-0abc1234"`
	} `json:"ReqInfo" validate:"required"`
}

// RegisterPublicIP godoc
// @ID register-publicip
// @Summary Register Public IP
// @Description Register a new Public IP with the specified name and CSP ID.
// @Tags [PublicIP Management]
// @Accept  json
// @Produce  json
// @Param PublicIPRegisterRequest body restruntime.PublicIPRegisterRequest true "Request body for registering a Public IP"
// @Success 200 {object} cres.PublicIPInfo "Details of the registered Public IP"
// @Failure 400 {object} SimpleMsg "Bad Request, possibly due to invalid JSON structure or missing fields"
// @Failure 404 {object} SimpleMsg "Resource Not Found"
// @Failure 500 {object} SimpleMsg "Internal Server Error"
// @Router /regpublicip [post]
func RegisterPublicIP(c echo.Context) error {
	cblog.Info("call RegisterPublicIP()")

	req := PublicIPRegisterRequest{}
	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}

	userIId := cres.IID{req.ReqInfo.Name, req.ReqInfo.CSPId}
	result, err := cmrt.RegisterPublicIP(req.ConnectionName, userIId)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}

	return c.JSON(http.StatusOK, result)
}

// UnregisterPublicIP godoc
// @ID unregister-publicip
// @Summary Unregister Public IP
// @Description Unregister a Public IP with the specified name.
// @Tags [PublicIP Management]
// @Accept  json
// @Produce  json
// @Param ConnectionRequest body restruntime.ConnectionRequest true "Request body for unregistering a Public IP"
// @Param Name path string true "The name of the Public IP to unregister"
// @Success 200 {object} BooleanInfo "Result of the unregister operation"
// @Failure 400 {object} SimpleMsg "Bad Request, possibly due to invalid JSON structure or missing fields"
// @Failure 404 {object} SimpleMsg "Resource Not Found"
// @Failure 500 {object} SimpleMsg "Internal Server Error"
// @Router /regpublicip/{Name} [delete]
func UnregisterPublicIP(c echo.Context) error {
	cblog.Info("call UnregisterPublicIP()")

	var req ConnectionRequest
	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}

	result, err := cmrt.UnregisterResource(req.ConnectionName, PUBLICIP, c.Param("Name"))
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}

	return c.JSON(http.StatusOK, &BooleanInfo{Result: strconv.FormatBool(result)})
}

// PublicIPListResponse is the response body for listing Public IPs.
type PublicIPListResponse struct {
	Result []*cres.PublicIPInfo `json:"publicip"`
}

// PublicIPCreateRequest represents the request body for creating a Public IP.
type PublicIPCreateRequest struct {
	ConnectionName  string `json:"ConnectionName" validate:"required" example:"aws-connection"`
	IDTransformMode string `json:"IDTransformMode,omitempty" validate:"omitempty" example:"ON"`
	ReqInfo         struct {
		Name    string          `json:"Name" validate:"required" example:"publicip-01"`
		TagList []cres.KeyValue `json:"TagList,omitempty" validate:"omitempty"`
	} `json:"ReqInfo" validate:"required"`
}

// CreatePublicIP godoc
// @ID create-publicip
// @Summary Create Public IP
// @Description Allocate a new Public IP address.
// @Tags [PublicIP Management]
// @Accept  json
// @Produce  json
// @Param PublicIPCreateRequest body restruntime.PublicIPCreateRequest true "Request body for creating a Public IP"
// @Success 200 {object} cres.PublicIPInfo "Details of the created Public IP"
// @Failure 400 {object} SimpleMsg "Bad Request, possibly due to invalid JSON structure or missing fields"
// @Failure 500 {object} SimpleMsg "Internal Server Error"
// @Router /publicip [post]
func CreatePublicIP(c echo.Context) error {
	cblog.Info("call CreatePublicIP()")

	req := PublicIPCreateRequest{}
	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}

	reqInfo := cres.PublicIPInfo{
		IId:     cres.IID{NameId: req.ReqInfo.Name},
		TagList: req.ReqInfo.TagList,
	}

	result, err := cmrt.CreatePublicIP(req.ConnectionName, PUBLICIP, reqInfo, req.IDTransformMode)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}

	return c.JSON(http.StatusOK, result)
}

// ListPublicIP godoc
// @ID list-publicip
// @Summary List Public IPs
// @Description Retrieve a list of Public IP addresses.
// @Tags [PublicIP Management]
// @Accept  json
// @Produce  json
// @Param ConnectionRequest body restruntime.ConnectionRequest true "Request body containing the Connection Name"
// @Success 200 {object} restruntime.PublicIPListResponse "List of Public IPs"
// @Failure 400 {object} SimpleMsg "Bad Request"
// @Failure 500 {object} SimpleMsg "Internal Server Error"
// @Router /publicip [get]
func ListPublicIP(c echo.Context) error {
	cblog.Info("call ListPublicIP()")

	var req ConnectionRequest
	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	// To support for Get-Query Param Type API
	if req.ConnectionName == "" {
		req.ConnectionName = c.QueryParam("ConnectionName")
	}

	infoList, err := cmrt.ListPublicIP(req.ConnectionName, PUBLICIP)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}

	var jsonResult struct {
		Result []*cres.PublicIPInfo `json:"publicip"`
	}
	if infoList == nil {
		infoList = []*cres.PublicIPInfo{}
	}
	jsonResult.Result = infoList

	return c.JSON(http.StatusOK, &jsonResult)
}

// GetPublicIP godoc
// @ID get-publicip
// @Summary Get Public IP
// @Description Retrieve details of a specific Public IP.
// @Tags [PublicIP Management]
// @Accept  json
// @Produce  json
// @Param ConnectionRequest body restruntime.ConnectionRequest true "Request body containing the Connection Name"
// @Param Name path string true "The name of the Public IP"
// @Success 200 {object} cres.PublicIPInfo "Details of the Public IP"
// @Failure 400 {object} SimpleMsg "Bad Request"
// @Failure 404 {object} SimpleMsg "Not Found"
// @Failure 500 {object} SimpleMsg "Internal Server Error"
// @Router /publicip/{Name} [get]
func GetPublicIP(c echo.Context) error {
	cblog.Info("call GetPublicIP()")

	var req ConnectionRequest
	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	// To support for Get-Query Param Type API
	if req.ConnectionName == "" {
		req.ConnectionName = c.QueryParam("ConnectionName")
	}

	result, err := cmrt.GetPublicIP(req.ConnectionName, PUBLICIP, c.Param("Name"))
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}

	return c.JSON(http.StatusOK, result)
}

// PublicIPAssociateRequest represents the request body for associating a Public IP.
// Flow A (Non-NCP/GCP): provide NICName (+ optional PrivateIP).
// Flow B (GCP): provide NICName as "{vmName}/nic{n}" (e.g. "my-vm/nic0").
// Flow C (NCP): provide VMName only.
type PublicIPAssociateRequest struct {
	ConnectionName string `json:"ConnectionName" validate:"required" example:"aws-connection"`
	ReqInfo        struct {
		VMName    string `json:"VMName,omitempty" validate:"omitempty" example:"my-vm-01"`       // NCP: required
		NICName   string `json:"NICName,omitempty" validate:"omitempty" example:"nic-01"`       // Non-NCP: required
		PrivateIP string `json:"PrivateIP,omitempty" validate:"omitempty" example:"10.0.1.11"` // Optional: specific private IP on NIC
	} `json:"ReqInfo" validate:"required"`
}

// AssociatePublicIP godoc
// @ID associate-publicip
// @Summary Associate Public IP with VM
// @Description Associate a Public IP address with a VM.
// @Tags [PublicIP Management]
// @Accept  json
// @Produce  json
// @Param PublicIPAssociateRequest body restruntime.PublicIPAssociateRequest true "Request body for associating a Public IP with a VM"
// @Param Name path string true "The name of the Public IP"
// @Success 200 {object} cres.PublicIPInfo "Updated Public IP info"
// @Failure 400 {object} SimpleMsg "Bad Request"
// @Failure 500 {object} SimpleMsg "Internal Server Error"
// @Router /publicip/{Name}/associate [put]
func AssociatePublicIP(c echo.Context) error {
	cblog.Info("call AssociatePublicIP()")

	req := PublicIPAssociateRequest{}
	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}

	result, err := cmrt.AssociatePublicIP(req.ConnectionName, c.Param("Name"), req.ReqInfo.VMName, req.ReqInfo.NICName, req.ReqInfo.PrivateIP)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}

	return c.JSON(http.StatusOK, result)
}

// DisassociatePublicIP godoc
// @ID disassociate-publicip
// @Summary Disassociate Public IP from VM
// @Description Remove the VM association from a Public IP address.
// @Tags [PublicIP Management]
// @Accept  json
// @Produce  json
// @Param ConnectionRequest body restruntime.ConnectionRequest true "Request body containing the Connection Name"
// @Param Name path string true "The name of the Public IP"
// @Success 200 {object} BooleanInfo "Result of the disassociate operation"
// @Failure 400 {object} SimpleMsg "Bad Request"
// @Failure 500 {object} SimpleMsg "Internal Server Error"
// @Router /publicip/{Name}/disassociate [put]
func DisassociatePublicIP(c echo.Context) error {
	cblog.Info("call DisassociatePublicIP()")

	var req ConnectionRequest
	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}

	result, err := cmrt.DisassociatePublicIP(req.ConnectionName, c.Param("Name"))
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}

	return c.JSON(http.StatusOK, &BooleanInfo{Result: strconv.FormatBool(result)})
}

// CountAllPublicIPs godoc
// @ID count-all-publicips
// @Summary Count All Public IPs
// @Description Get the total number of Public IPs registered across all connections.
// @Tags [PublicIP Management]
// @Produce  json
// @Success 200 {object} CountResponse "Total count of Public IPs"
// @Failure 500 {object} SimpleMsg "Internal Server Error"
// @Router /countpublicip [get]
func CountAllPublicIPs(c echo.Context) error {
	count, err := cmrt.CountAllPublicIPs()
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, CountResponse{Count: int(count)})
}

// CountPublicIPsByConnection godoc
// @ID count-publicip-by-connection
// @Summary Count Public IPs by Connection
// @Description Get the total number of Public IPs for a specific connection.
// @Tags [PublicIP Management]
// @Produce  json
// @Param ConnectionName path string true "The name of the Connection"
// @Success 200 {object} CountResponse "Total count of Public IPs for the connection"
// @Failure 500 {object} SimpleMsg "Internal Server Error"
// @Router /countpublicip/{ConnectionName} [get]
func CountPublicIPsByConnection(c echo.Context) error {
	count, err := cmrt.CountPublicIPsByConnection(c.Param("ConnectionName"))
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, CountResponse{Count: int(count)})
}

// DeletePublicIP godoc
// @ID delete-publicip
// @Summary Delete Public IP
// @Description Release (delete) a Public IP address.
// @Tags [PublicIP Management]
// @Accept  json
// @Produce  json
// @Param ConnectionRequest body restruntime.ConnectionRequest true "Request body containing the Connection Name"
// @Param Name path string true "The name of the Public IP to delete"
// @Success 200 {object} BooleanInfo "Result of the delete operation"
// @Failure 400 {object} SimpleMsg "Bad Request"
// @Failure 500 {object} SimpleMsg "Internal Server Error"
// @Router /publicip/{Name} [delete]
func DeletePublicIP(c echo.Context) error {
	cblog.Info("call DeletePublicIP()")

	var req struct {
		ConnectionName string
		Force          string
	}
	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}

	result, err := cmrt.DeletePublicIP(req.ConnectionName, PUBLICIP, c.Param("Name"), req.Force)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}

	return c.JSON(http.StatusOK, &BooleanInfo{Result: strconv.FormatBool(result)})
}

// listAllPublicIP godoc
// @ID list-all-publicip
// @Summary List All PublicIPs in a Connection
// @Description Retrieve a comprehensive list of all PublicIPs associated with a specific connection, <br> including those mapped between CB-Spider and the CSP, <br> only registered in CB-Spider's metadata, <br> and only existing in the CSP.
// @Tags [PublicIP Management]
// @Accept  json
// @Produce  json
// @Param ConnectionName query string true "The name of the Connection to list PublicIPs for"
// @Success 200 {object} AllResourceListResponse "List of all PublicIPs within the specified connection, including PublicIPs in CB-Spider only, CSP only, and mapped between both."
// @Failure 400 {object} SimpleMsg "Bad Request, possibly due to invalid query parameter"
// @Failure 404 {object} SimpleMsg "Resource Not Found"
// @Failure 500 {object} SimpleMsg "Internal Server Error"
// @Router /allpublicip [get]
func ListAllPublicIP(c echo.Context) error {
	cblog.Info("call ListAllPublicIP()")

	var req ConnectionRequest
	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}

	// To support for Get-Query Param Type API
	if req.ConnectionName == "" {
		req.ConnectionName = c.QueryParam("ConnectionName")
	}

	allResourceList, err := cmrt.ListAllResource(req.ConnectionName, PUBLICIP)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}

	return c.JSON(http.StatusOK, &allResourceList)
}

// listAllPublicIPInfo godoc
// @ID list-all-publicip-info
// @Summary List All PublicIP Info
// @Description Retrieve a comprehensive list of all PublicIP information associated with a specific connection, <br> including those mapped between CB-Spider and the CSP, <br> only registered in CB-Spider's metadata, <br> and only existing in the CSP.
// @Tags [PublicIP Management]
// @Accept  json
// @Produce  json
// @Param ConnectionName query string true "The name of the Connection to list PublicIP information for"
// @Success 200 {object} AllResourceInfoListResponse "List of all PublicIP information within the specified connection, including PublicIPs in CB-Spider only, CSP only, and mapped between both."
// @Failure 400 {object} SimpleMsg "Bad Request, possibly due to invalid query parameter"
// @Failure 404 {object} SimpleMsg "Resource Not Found"
// @Failure 500 {object} SimpleMsg "Internal Server Error"
// @Router /allpublicipinfo [get]
func ListAllPublicIPInfo(c echo.Context) error { return listAllResourceInfo(c, cres.PUBLICIP) }

// deleteCSPPublicIP godoc
// @ID delete-csp-publicip
// @Summary Delete CSP PublicIP
// @Description Delete a specified CSP PublicIP that is not managed by CB-Spider.
// @Tags [PublicIP Management]
// @Accept  json
// @Produce  json
// @Param ConnectionRequest body restruntime.ConnectionRequest true "Request body for deleting a CSP PublicIP"
// @Param Id path string true "The CSP PublicIP ID to delete"
// @Success 200 {object} BooleanInfo "Result of the delete operation"
// @Failure 400 {object} SimpleMsg "Bad Request, possibly due to invalid JSON structure or missing fields"
// @Failure 404 {object} SimpleMsg "Resource Not Found"
// @Failure 500 {object} SimpleMsg "Internal Server Error"
// @Router /csppublicip/{Id} [delete]
func DeleteCSPPublicIP(c echo.Context) error {
	cblog.Info("call DeleteCSPPublicIP()")

	var req ConnectionRequest
	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}

	result, _, err := cmrt.DeleteCSPResource(req.ConnectionName, PUBLICIP, c.Param("Id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}

	return c.JSON(http.StatusOK, &BooleanInfo{Result: strconv.FormatBool(result)})
}
