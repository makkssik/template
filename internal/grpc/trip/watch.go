package trip

import (
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	domain "github.com/makkssik/template/internal/domain/trip"
	pb "github.com/makkssik/template/internal/generated/trip/v1"
	"github.com/makkssik/template/internal/grpc/trip/convert"
)

func (s *Service) WatchTripPositions(req *pb.WatchTripPositionsRequest, stream pb.TripService_WatchTripPositionsServer) error {
	id, err := convert.ID(req.GetTripId(), "trip_id")
	if err != nil {
		return err
	}
	sub, unsubscribe := s.hub.Subscribe(id)
	defer unsubscribe()
	t, err := s.watchGetter.GetTrip(stream.Context(), id)
	if err != nil {
		return err
	}
	if t.Status == domain.StatusCompleted {
		return nil
	}
	if err := stream.SendHeader(metadata.MD{}); err != nil {
		return err
	}

	sent := make(chan error, 1)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case p, ok := <-sub.Points():
				if !ok {
					sent <- nil
					return
				}
				if err := stream.Send(convert.PositionMessage(p)); err != nil {
					sent <- err
					return
				}
			}
		}
	}()
	select {
	case <-stream.Context().Done():
		return stream.Context().Err()
	case <-s.hub.Stopped():
		return nil
	case err := <-sent:
		select {
		case <-sub.Done():
			if sub.Err() != nil {
				return status.Error(codes.ResourceExhausted, sub.Err().Error())
			}
		default:
		}
		return err
	case <-sub.Done():
		if err := sub.Err(); err != nil {
			return status.Error(codes.ResourceExhausted, err.Error())
		}
		timer := time.NewTimer(s.drainTimeout)
		defer timer.Stop()
		select {
		case err := <-sent:
			return err
		case <-stream.Context().Done():
			return stream.Context().Err()
		case <-s.hub.Stopped():
			return nil
		case <-timer.C:
			return status.Error(codes.DeadlineExceeded, "position stream drain timed out")
		}
	}
}
