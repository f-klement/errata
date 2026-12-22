package openapi

import (
	"slices"
	"strings"
)

// kind is the OpenAPI object a place holds, where the plugin knows it
// from the place's position. It is the one record of where OpenAPI allows
// a $ref, for the path walk and the selectors alike: a $ref where the
// object's type allows none is followed by a resolver of every $ref and
// refused by a reader of OpenAPI's types, so it makes the rule unknown.
type kind uint8

const (
	kindNone            kind = iota // not known; a $ref follows the role's other rules
	kindPlain                       // a field of a known object, and all below it: no $ref
	kindDocument                    // the document's top
	kindServers                     // a list of Server Objects
	kindServer                      // a Server Object
	kindServerURL                   // a Server Object's url, which a client fills its variables into
	kindVariables                   // a Server Object's variables
	kindPaths                       // the document's paths
	kindPathItems                   // a map of names to Path Items: 3.1's webhooks and components' pathItems
	kindPathItem                    // a Path Item, which may be a $ref
	kindOperations                  // 3.2's additionalOperations
	kindOperation                   // an operation
	kindCallbacks                   // a map of names to callbacks
	kindCallback                    // a callback, which may be a $ref, of expressions to Path Items
	kindParameters                  // a list of Parameters
	kindParameterMap                // components' parameters
	kindParameter                   // a Parameter, which may be a $ref
	kindRequestBodies               // components' requestBodies
	kindRequestBody                 // a Request Body, which may be a $ref
	kindResponses                   // a map of status codes or names to Responses
	kindResponse                    // a Response, which may be a $ref
	kindHeaders                     // a map of names to Headers
	kindHeader                      // a Header, which may be a $ref
	kindContent                     // a map of media types to Media Type Objects
	kindMediaType                   // a Media Type Object, a $ref from 3.2
	kindEncodings                   // a map of names to Encoding Objects
	kindEncodingList                // 3.2's prefixEncoding, a list of Encoding Objects
	kindEncoding                    // an Encoding Object
	kindLinks                       // a map of names to Links
	kindLink                        // a Link, which may be a $ref
	kindComponents                  // the document's components
	kindSecuritySchemes             // components' securitySchemes
	kindSecurityScheme              // a Security Scheme, which may be a $ref
	kindSchemas                     // a map of names to schemas: components' schemas, Swagger's definitions
	kindSchema                      // a schema, which may be a $ref; the roles alone read what is below it
	kindExamples                    // a map of names to Example Objects
	kindExample                     // an Example Object, which may be a $ref

	kindSwaggerDocument     // a Swagger document's top
	kindSwaggerParameters   // a list of Swagger Parameters
	kindSwaggerParameterMap // a Swagger document's parameters
	kindSwaggerParameter    // a Swagger Parameter, which may be a $ref
	kindSwaggerResponses    // a map of status codes or names to Swagger Responses
	kindSwaggerResponse     // a Swagger Response, which may be a $ref
)

// shape is what OpenAPI's types say of one kind: whether a $ref may stand
// for it, and the kinds of its members and elements.
type shape struct {
	noRef    bool            // OpenAPI allows no $ref for it
	refSince int             // a $ref is allowed from OpenAPI 3.refSince on, when not 0
	closed   bool            // each member keys does not name is a plain field
	keys     map[string]kind // the kinds of its named members
	since    map[string]int  // the OpenAPI 3 minor that adds a named member after 3.0: before it, a plain field
	each     kind            // the kind of each other member, in a map of names
	item     kind            // the kind of each element, in a list
}

// shapes are the kinds' shapes, as OpenAPI 3.0, 3.1 and 3.2 and Swagger 2.0
// define them. Every object the table knows is closed: a field its keys do
// not name is plain, whether its version defines it as a string, a list of
// strings or a map that holds no Reference Object, or does not define it.
// A Path Item's methods are operations too, each version's (methods).
var shapes = map[kind]shape{
	kindPlain: {noRef: true, closed: true, item: kindPlain},
	kindDocument: {noRef: true, closed: true, keys: map[string]kind{
		"servers": kindServers, "paths": kindPaths, "webhooks": kindPathItems, "components": kindComponents,
	}, since: map[string]int{"webhooks": 1}},
	kindServers:   {noRef: true, item: kindServer},
	kindServer:    {noRef: true, closed: true, keys: map[string]kind{"url": kindServerURL, "variables": kindVariables}},
	kindServerURL: {noRef: true, closed: true},
	kindVariables: {noRef: true, each: kindPlain},
	kindPaths:     {noRef: true, each: kindPathItem},
	kindPathItems: {noRef: true, each: kindPathItem},
	kindPathItem: {closed: true, keys: map[string]kind{
		"servers": kindServers, "parameters": kindParameters, "additionalOperations": kindOperations,
	}, since: map[string]int{"additionalOperations": 2}},
	kindOperations: {noRef: true, each: kindOperation},
	kindOperation: {noRef: true, closed: true, keys: map[string]kind{
		"servers": kindServers, "parameters": kindParameters, "requestBody": kindRequestBody,
		"responses": kindResponses, "callbacks": kindCallbacks,
	}},
	kindCallbacks:     {noRef: true, each: kindCallback},
	kindCallback:      {each: kindPathItem},
	kindParameters:    {noRef: true, item: kindParameter},
	kindParameterMap:  {noRef: true, each: kindParameter},
	kindParameter:     {closed: true, keys: map[string]kind{"schema": kindSchema, "examples": kindExamples, "content": kindContent}},
	kindRequestBodies: {noRef: true, each: kindRequestBody},
	kindRequestBody:   {closed: true, keys: map[string]kind{"content": kindContent}},
	kindResponses:     {noRef: true, each: kindResponse},
	kindResponse: {closed: true, keys: map[string]kind{
		"headers": kindHeaders, "content": kindContent, "links": kindLinks,
	}},
	kindHeaders: {noRef: true, each: kindHeader},
	kindHeader:  {closed: true, keys: map[string]kind{"schema": kindSchema, "examples": kindExamples, "content": kindContent}},
	kindContent: {noRef: true, each: kindMediaType},
	kindMediaType: {noRef: true, refSince: 2, closed: true, keys: map[string]kind{
		"schema": kindSchema, "itemSchema": kindSchema, "examples": kindExamples,
		"encoding": kindEncodings, "prefixEncoding": kindEncodingList, "itemEncoding": kindEncoding,
	}, since: map[string]int{"itemSchema": 2, "prefixEncoding": 2, "itemEncoding": 2}},
	kindEncodings:    {noRef: true, each: kindEncoding},
	kindEncodingList: {noRef: true, item: kindEncoding},
	kindEncoding: {noRef: true, closed: true, keys: map[string]kind{
		"headers": kindHeaders, "encoding": kindEncodings, "prefixEncoding": kindEncodingList, "itemEncoding": kindEncoding,
	}, since: map[string]int{"encoding": 2, "prefixEncoding": 2, "itemEncoding": 2}},
	kindLinks: {noRef: true, each: kindLink},
	kindLink:  {closed: true, keys: map[string]kind{"server": kindServer}},
	kindComponents: {noRef: true, closed: true, keys: map[string]kind{
		"schemas": kindSchemas, "responses": kindResponses, "parameters": kindParameterMap,
		"examples": kindExamples, "requestBodies": kindRequestBodies, "headers": kindHeaders,
		"securitySchemes": kindSecuritySchemes, "links": kindLinks, "callbacks": kindCallbacks,
		"pathItems": kindPathItems, "mediaTypes": kindContent,
	}, since: map[string]int{"pathItems": 1, "mediaTypes": 2}},
	kindSecuritySchemes: {noRef: true, each: kindSecurityScheme},
	kindSecurityScheme:  {closed: true},
	kindSchemas:         {noRef: true, each: kindSchema},
	kindSchema:          {},
	kindExamples:        {noRef: true, each: kindExample},
	kindExample:         {closed: true},

	kindSwaggerDocument: {noRef: true, closed: true, keys: map[string]kind{
		"paths": kindPaths, "definitions": kindSchemas, "parameters": kindSwaggerParameterMap,
		"responses": kindSwaggerResponses,
	}},
	kindSwaggerParameters:   {noRef: true, item: kindSwaggerParameter},
	kindSwaggerParameterMap: {noRef: true, each: kindSwaggerParameter},
	kindSwaggerParameter:    {closed: true, keys: map[string]kind{"schema": kindSchema}},
	kindSwaggerResponses:    {noRef: true, each: kindSwaggerResponse},
	kindSwaggerResponse:     {closed: true, keys: map[string]kind{"schema": kindSchema}},
}

// swaggerKinds are the kinds of Swagger 2.0, by the kind OpenAPI 3 has
// at the same position. Swagger's parameters, responses and top differ
// from OpenAPI 3's, so they have kinds of their own. The fields of an
// Operation that only OpenAPI 3 defines (servers, requestBody, callbacks)
// are plain fields, as is a Path Item's additionalOperations, which only
// 3.2 defines (shape.since); any other kind Swagger does not have is not
// known.
var swaggerKinds = map[kind]kind{
	kindPlain: kindPlain, kindPaths: kindPaths, kindPathItem: kindPathItem, kindOperation: kindOperation,
	kindServers: kindPlain, kindRequestBody: kindPlain, kindCallbacks: kindPlain,
	kindSchemas: kindSchemas, kindSchema: kindSchema,
	kindDocument: kindSwaggerDocument, kindParameters: kindSwaggerParameters, kindResponses: kindSwaggerResponses,
	kindSwaggerDocument: kindSwaggerDocument, kindSwaggerParameters: kindSwaggerParameters,
	kindSwaggerParameterMap: kindSwaggerParameterMap, kindSwaggerParameter: kindSwaggerParameter,
	kindSwaggerResponses: kindSwaggerResponses, kindSwaggerResponse: kindSwaggerResponse,
}

// childKind is the kind of the member k of a mapping of the kind at. A
// member the document's version does not define yet is a plain field,
// which its readers ignore or refuse while a resolver of every $ref
// follows a $ref below it.
func (rd *reader) childKind(at kind, k string) kind {
	if at == kindPathItem && slices.Contains(methods(rd.v), k) {
		return kindOperation
	}
	s := shapes[at]
	c, ok := s.keys[k]
	switch {
	case ok && !rd.defines(s, k):
		c = kindPlain
	case ok:
	case s.each != kindNone && !strings.HasPrefix(k, "x-"):
		c = s.each
	case s.closed:
		c = kindPlain
	}
	return rd.inVersion(c)
}

// defines reports whether the document's version defines the member k
// that the shape s names: every version does, unless s.since names a
// later OpenAPI 3 minor. Swagger 2.0 defines none of those.
func (rd *reader) defines(s shape, k string) bool {
	m, ok := s.since[k]
	return !ok || rd.v.atLeast3(m)
}

// itemKind is the kind of an element of a list of the kind at.
func (rd *reader) itemKind(at kind) kind {
	return rd.inVersion(shapes[at].item)
}

// inVersion is k in the document's version: Swagger's own kind in Swagger
// 2.0 (swaggerKinds), and k itself in OpenAPI 3.
func (rd *reader) inVersion(k kind) kind {
	if rd.v.major == 2 {
		return swaggerKinds[k]
	}
	return k
}

// noRef reports whether OpenAPI allows no $ref for an object of the kind
// k in the document's version.
func (rd *reader) noRef(k kind) bool {
	s := shapes[k]
	return s.noRef && (s.refSince == 0 || !rd.v.atLeast3(s.refSince))
}
