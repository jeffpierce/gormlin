package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

func workCommandReservationIdentity(command seam.WorkDispatchCommand, producer seam.WorkProducerIdentity) any {
	return struct {
		Command  seam.WorkDispatchCommand  `json:"command"`
		Producer seam.WorkProducerIdentity `json:"producer"`
	}{command, producer}
}

func guiCommandReservationIdentity(command seam.SendCommand) any {
	return struct {
		Command        seam.SendCommand           `json:"command"`
		Origin         *seam.AcceptedOrigin       `json:"origin"`
		Endpoint       seam.SurfaceEndpoint       `json:"endpoint"`
		InboxItems     []seam.OpaqueID            `json:"inbox_items"`
		InboxBatch     []seam.InboxItem           `json:"inbox_batch"`
		Credential     seam.CredentialReferenceID `json:"credential"`
		ChosenFromPool *seam.RouteModelIntent     `json:"chosen_from_pool"`
	}{command, command.Origin, command.Origin.Endpoint, command.InboxItems, command.InboxBatch, command.ExpectedCredentialReference, command.ChosenFromPool}
}

func orphanCommandReservationIdentity(command seam.OrphanReleaseCommand) any {
	var dag *seam.DAGWorkerIdentity
	var originEndpoint seam.SurfaceEndpoint
	var dagOriginEndpoint seam.SurfaceEndpoint
	if command.Recovery != nil {
		dag = command.Recovery.Actor.DAG
		originEndpoint = command.Recovery.Actor.Origin.Endpoint
		if dag != nil {
			dagOriginEndpoint = dag.Origin.Endpoint
		}
	}
	return struct {
		Command           seam.OrphanReleaseCommand      `json:"command"`
		Endpoint          seam.SurfaceEndpoint           `json:"endpoint"`
		Recovery          *seam.WorkerRecoveryInvocation `json:"recovery"`
		DAG               *seam.DAGWorkerIdentity        `json:"recovery_dag"`
		OriginEndpoint    seam.SurfaceEndpoint           `json:"recovery_origin_endpoint"`
		DAGOriginEndpoint seam.SurfaceEndpoint           `json:"recovery_dag_origin_endpoint"`
	}{command, command.Endpoint, command.Recovery, dag, originEndpoint, dagOriginEndpoint}
}
