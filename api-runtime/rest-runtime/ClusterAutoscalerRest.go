// Cloud Control Manager's Rest Runtime of CB-Spider.
//
// REST API for the node autoscaler information and scale-down settings of a Kubernetes Cluster.
//
// by CB-Spider Team, 2026.12.

package restruntime

import (
	"errors"
	"net/http"

	cmrt "github.com/cloud-barista/cb-spider/api-runtime/common-runtime"
	cres "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"

	"github.com/labstack/echo/v4"
)

// ClusterAutoscalerSetRequest represents the request body for changing the scale-down settings of a Cluster.
type ClusterAutoscalerSetRequest struct {
	ConnectionName string                         `json:"ConnectionName" validate:"required" example:"azure-connection"`
	ReqInfo        cres.ClusterAutoscalerSettings `json:"ReqInfo" validate:"required"`
}

func clusterAutoscalerHTTPError(err error) error {
	if errors.Is(err, cres.ErrClusterAutoscalerNotSupported) {
		return echo.NewHTTPError(http.StatusNotImplemented, err.Error())
	}
	return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
}

// getClusterAutoscaler godoc
// @ID get-cluster-autoscaler
// @Summary Get the Node Autoscaler of a Cluster
// @Description Get the node autoscaler of a Cluster (BuiltIn, Addon or None) and its scale-down settings, read through the CSP API. <br> Support tells, per setting, whether the CSP API can read and write it (ReadWrite, ReadOnly, WriteOnly, NotSupported). <br> Returns 501 when the driver does not support this API.
// @Tags [Cluster Management]
// @Accept  json
// @Produce  json
// @Param Name path string true "The name of the Cluster"
// @Param ConnectionName query string true "The name of the Connection to use"
// @Success 200 {object} cres.ClusterAutoscalerInfo "Node autoscaler of the Cluster"
// @Failure 400 {object} SimpleMsg "Bad Request, possibly due to missing parameters"
// @Failure 500 {object} SimpleMsg "Internal Server Error"
// @Failure 501 {object} SimpleMsg "Not Implemented for this CSP"
// @Router /cluster/{Name}/autoscaler [get]
func GetClusterAutoscaler(c echo.Context) error {
	cblog.Info("call GetClusterAutoscaler()")

	var req ConnectionRequest
	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	// To support for Get-Query Param Type API
	if req.ConnectionName == "" {
		req.ConnectionName = c.QueryParam("ConnectionName")
	}

	result, err := cmrt.GetClusterAutoscaler(req.ConnectionName, c.Param("Name"))
	if err != nil {
		return clusterAutoscalerHTTPError(err)
	}
	return c.JSON(http.StatusOK, &result)
}

// setClusterAutoscaler godoc
// @ID set-cluster-autoscaler
// @Summary Change the Scale-down Settings of a Cluster
// @Description Change the scale-down settings of the node autoscaler of a Cluster through the CSP API. Only the settings given are changed. <br> A setting that the CSP API cannot write (see Support in the GET result) is rejected with 501 before anything is changed. <br> Ranges: minutes 1-1440, utilization threshold greater than 0 and at most 1. <br> When Scope is NodeGroup (e.g., NHN), the change is applied to every node group of the Cluster.
// @Tags [Cluster Management]
// @Accept  json
// @Produce  json
// @Param Name path string true "The name of the Cluster"
// @Param ClusterAutoscalerSetRequest body restruntime.ClusterAutoscalerSetRequest true "Request body for changing the scale-down settings"
// @Success 200 {object} cres.ClusterAutoscalerInfo "Node autoscaler of the Cluster after the change"
// @Failure 400 {object} SimpleMsg "Bad Request, possibly due to missing parameters"
// @Failure 500 {object} SimpleMsg "Internal Server Error, including out-of-range values"
// @Failure 501 {object} SimpleMsg "Not Implemented for this CSP or setting"
// @Router /cluster/{Name}/autoscaler [put]
func SetClusterAutoscaler(c echo.Context) error {
	cblog.Info("call SetClusterAutoscaler()")

	var req ClusterAutoscalerSetRequest
	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}

	result, err := cmrt.SetClusterAutoscaler(req.ConnectionName, c.Param("Name"), req.ReqInfo)
	if err != nil {
		return clusterAutoscalerHTTPError(err)
	}
	return c.JSON(http.StatusOK, &result)
}
