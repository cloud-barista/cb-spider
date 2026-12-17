// Cloud Control Manager's Rest Runtime of CB-Spider.
//
// REST API for the Kubernetes node labels and taints of a node group of a Cluster.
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

// NodeGroupLabelSetRequest represents the request body for replacing the node labels and taints of a node group.
type NodeGroupLabelSetRequest struct {
	ConnectionName string `json:"ConnectionName" validate:"required" example:"aws-connection"`
	ReqInfo        struct {
		Labels []cres.KeyValue  `json:"Labels"`
		Taints []cres.NodeTaint `json:"Taints"`
	} `json:"ReqInfo" validate:"required"`
}

func nodeGroupLabelHTTPError(err error) error {
	if errors.Is(err, cres.ErrNodeGroupLabelsNotSupported) {
		return echo.NewHTTPError(http.StatusNotImplemented, err.Error())
	}
	return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
}

// getNodeGroupLabels godoc
// @ID get-nodegroup-labels
// @Summary Get the Node Labels and Taints of a Node Group
// @Description Get the Kubernetes node labels and taints that are part of a node group's definition at the CSP, read through the CSP API. <br> Unlike labels and taints set with kubectl, they stay when the CSP replaces or adds nodes. <br> ApplyScope tells whether a change reaches existing nodes (AllNodes) or only nodes created later (NewNodes). <br> Labels and taints that the CSP or the driver manages are not included. <br> Returns 501 when the driver does not support this API.
// @Tags [Cluster Management]
// @Accept  json
// @Produce  json
// @Param Name path string true "The name of the Cluster"
// @Param NodeGroupName path string true "The name of the NodeGroup"
// @Param ConnectionName query string true "The name of the Connection to use"
// @Success 200 {object} cres.NodeGroupLabelInfo "Node labels and taints of the node group"
// @Failure 400 {object} SimpleMsg "Bad Request, possibly due to missing parameters"
// @Failure 500 {object} SimpleMsg "Internal Server Error"
// @Failure 501 {object} SimpleMsg "Not Implemented for this CSP"
// @Router /cluster/{Name}/nodegroup/{NodeGroupName}/labels [get]
func GetNodeGroupLabels(c echo.Context) error {
	cblog.Info("call GetNodeGroupLabels()")

	var req ConnectionRequest
	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	// To support for Get-Query Param Type API
	if req.ConnectionName == "" {
		req.ConnectionName = c.QueryParam("ConnectionName")
	}

	result, err := cmrt.GetNodeGroupLabels(req.ConnectionName, c.Param("Name"), c.Param("NodeGroupName"))
	if err != nil {
		return nodeGroupLabelHTTPError(err)
	}
	return c.JSON(http.StatusOK, &result)
}

// setNodeGroupLabels godoc
// @ID set-nodegroup-labels
// @Summary Replace the Node Labels and Taints of a Node Group
// @Description Replace the Kubernetes node labels and taints of a node group through the CSP API. The given lists replace the current ones; an empty list removes them all. <br> Keys and values follow Kubernetes rules; the prefixes kubernetes.io and k8s.io are reserved. Taint effects: NoSchedule, PreferNoSchedule, NoExecute. <br> Taints for a CSP that cannot set them (TaintsSupported=false) are rejected with 501 before anything is changed. <br> The call returns after the CSP accepts the change (and finishes its update operation when it gives one).
// @Tags [Cluster Management]
// @Accept  json
// @Produce  json
// @Param Name path string true "The name of the Cluster"
// @Param NodeGroupName path string true "The name of the NodeGroup"
// @Param NodeGroupLabelSetRequest body restruntime.NodeGroupLabelSetRequest true "Request body for replacing the node labels and taints"
// @Success 200 {object} cres.NodeGroupLabelInfo "Node labels and taints of the node group after the change"
// @Failure 400 {object} SimpleMsg "Bad Request, possibly due to missing parameters"
// @Failure 500 {object} SimpleMsg "Internal Server Error, including invalid keys, values or effects"
// @Failure 501 {object} SimpleMsg "Not Implemented for this CSP, or taints not supported"
// @Router /cluster/{Name}/nodegroup/{NodeGroupName}/labels [put]
func SetNodeGroupLabels(c echo.Context) error {
	cblog.Info("call SetNodeGroupLabels()")

	var req NodeGroupLabelSetRequest
	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}

	result, err := cmrt.SetNodeGroupLabels(req.ConnectionName, c.Param("Name"), c.Param("NodeGroupName"), req.ReqInfo.Labels, req.ReqInfo.Taints)
	if err != nil {
		return nodeGroupLabelHTTPError(err)
	}
	return c.JSON(http.StatusOK, &result)
}
